package codex

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt in with DAYGUILD_TEST_MINIFLARE=1 and make miniflare available to Node
// (e.g. NODE_PATH pointing to a test installation). Only the Dayguild
// control plane is stubbed. All file transfers go over verified TLS to the
// unmodified gateway and an ephemeral Miniflare R2 bucket on loopback.
func TestResultMiniflare(t *testing.T) {
	if os.Getenv("DAYGUILD_TEST_MINIFLARE") != "1" {
		t.Skip("requires local Miniflare")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	transport := resultMiniflare(t, ctx, secret[:])
	defer transport.CloseIdleConnections()
	sign := func(input string) string {
		mac := hmac.New(sha256.New, secret[:])
		mac.Write([]byte(input))
		return hex.EncodeToString(mac.Sum(nil))
	}
	w, j, root := resultFixture(t)
	guild := strings.Repeat("a", 24)
	dir := root.Name()
	q := resultQueue{Manifest: ResultManifest{Title: "R2 compatibility"}, Ticket: "test-upload"}
	issueLink := func(key string, f ResultFile) string {
		grant, _ := json.Marshal(object{"mode": "write", "aud": resultTestOrigin, "key": key, "guild": guild, "size": f.Size, "sha256": f.SHA256, "exp": time.Now().Unix() + 120})
		b := base64.RawURLEncoding.EncodeToString(grant)
		return resultTestOrigin + "/v1/file?t=" + b + "." + sign("link\n"+b)
	}
	var links, keys []string
	for i, size := range []int{100, int(resultPartSize) + 53} {
		data := bytes.Repeat([]byte{7}, size)
		copy(data, "RIFF----WAVE")
		file := ResultFile{Kind: "audio", Name: fmt.Sprintf("part%d.wav", i), Size: int64(size), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
		resultWrite(t, root, stagedName(i), data)
		q.Manifest.Files = append(q.Manifest.Files, file)
		key := "dayguild/v1/" + guild + "/test-project/" + strings.Repeat("d", 24) + "/" + fmt.Sprintf("%024x", i+1)
		links = append(links, issueLink(key, file))
		keys = append(keys, key)
	}
	// Verify rejected requests over the same TLS channel before the real
	// client creates the two objects. The invalid key is correctly signed.
	for link, want := range map[string]int{
		issueLink(keys[0]+"/extra", q.Manifest.Files[0]): http.StatusForbidden,
		links[0]: http.StatusBadRequest,
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, link, strings.NewReader("wrong byte count"))
		if err != nil {
			t.Fatal("invalid fixture URL")
		}
		resp, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatalf("loopback TLS: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("expected status %d, received %d", want, resp.StatusCode)
		}
	}
	var one, parts, complete, finished int
	w.client.Transport = mockHTTP(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "example.test" {
			var data struct {
				Op       string
				Receipts []string
			}
			if r.URL.Path != "/guild/worker/results" || r.Header.Get("Authorization") != "Bearer "+w.Token || json.NewDecoder(r.Body).Decode(&data) != nil {
				t.Fatal("unexpected control request")
			}
			switch data.Op {
			case "start":
				return resultReply(200, object{"urls": links})
			case "finish":
				if len(data.Receipts) != len(keys) {
					t.Fatal("missing storage receipt")
				}
				for i, receipt := range data.Receipts {
					version, sig, ok := strings.Cut(receipt, ".")
					f := q.Manifest.Files[i]
					expected := sign(fmt.Sprintf("receipt\n%s\n%d\n%s\n%s", keys[i], f.Size, f.SHA256, version))
					if !ok || !identifier.MatchString(version) || len(version) > 100 || !hmac.Equal([]byte(sig), []byte(expected)) {
						t.Fatalf("invalid receipt %d", i)
					}
				}
				finished++
				return resultReply(200, object{"ok": true})
			default:
				t.Fatal("unexpected control operation")
			}
		}
		if r.URL.Scheme+"://"+r.URL.Host != resultTestOrigin || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected destination or inherited credentials")
		}
		action := r.URL.Query().Get("action")
		switch action {
		case "":
			one++
		case "part":
			parts++
			expected := resultPartSize
			if parts == 2 {
				expected = 53
			}
			if r.ContentLength != expected {
				t.Fatalf("part %d has unexpected length %d", parts, r.ContentLength)
			}
		case "complete":
			complete++
		}
		res, err := transport.RoundTrip(r)
		if err != nil {
			t.Fatalf("loopback TLS: %v", err)
		}
		if res.TLS == nil || len(res.TLS.VerifiedChains) == 0 || res.StatusCode != 200 {
			t.Fatalf("gateway %s %s returned HTTP %d", r.Method, action, res.StatusCode)
		}
		if action == "create" || action == "part" {
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			var reply storageReply
			if err != nil || json.Unmarshal(body, &reply) != nil {
				t.Fatal("invalid upload response")
			}
			res.Body = io.NopCloser(bytes.NewReader(body))
			t.Logf("gateway %s upload ID length %d, ETag length %d", action, len(reply.UploadID), len(reply.ETag))
		}
		return res, nil
	})
	if err := w.transferResult(ctx, dir, root, w.Execution.Publishers[j.ProjectID], &q); err != nil {
		t.Fatal(err)
	}
	// Lost local journal after a confirmed upload. Both calls must use status
	// receipts and avoid replacing either completed object.
	q.Receipts = nil
	if err := w.transferResult(ctx, dir, root, w.Execution.Publishers[j.ProjectID], &q); err != nil {
		t.Fatal(err)
	}
	if one != 1 || parts != 2 || complete != 1 || finished != 2 {
		t.Fatalf("unexpected replay %d %d %d %d", one, parts, complete, finished)
	}
}

func resultMiniflare(t *testing.T, ctx context.Context, secret []byte) *http.Transport {
	t.Helper()
	local := t.TempDir()
	target, _ := url.Parse(resultTestOrigin)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(5 * time.Minute), DNSNames: []string{target.Hostname()}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pemCert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if !pool.AppendCertsFromPEM(pemCert) || os.WriteFile(filepath.Join(local, "cert.pem"), pemCert, 0600) != nil || os.WriteFile(filepath.Join(local, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: priv}), 0600) != nil {
		t.Fatal("temporary TLS keypair")
	}
	const launch = `
const {Miniflare, Response, convertV4MiniflareOptions} = require("miniflare");
const {join,resolve} = require("node:path");
const {readFileSync} = require("node:fs");
(async()=>{
 const dir = process.argv[1];
 const mf = new Miniflare(convertV4MiniflareOptions({
   modules:true,scriptPath:resolve("storage/gateway.mjs"),compatibilityDate:"2025-11-01",
   host:"127.0.0.1",port:0,https:true,httpsKey:readFileSync(join(dir,"key.pem"),"utf8"),httpsCert:readFileSync(join(dir,"cert.pem"),"utf8"),
   r2Buckets:["RESULTS"],bindings:{RESULTS_SIGNING_KEY:process.env.TEST_STORAGE_KEY},
   outboundService:async()=>new Response(null,{status:403}),
 }));
 console.log((await mf.ready).href);
 process.stdin.resume();
 process.stdin.once("end",async()=>{await mf.dispose();process.exit(0)});
})().catch(err=>{console.error(err);process.exit(1)});
`
	cmd := exec.CommandContext(ctx, "node", "-e", launch, local)
	cmd.Dir = "../.."
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMPDIR=" + local, "HOME=" + local, "NODE_PATH=" + os.Getenv("NODE_PATH"), "TEST_STORAGE_KEY=" + hex.EncodeToString(secret)}
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	address, parseErr := url.Parse(strings.TrimSpace(line))
	if err != nil || parseErr != nil || address.Scheme != "https" || address.Hostname() != "127.0.0.1" || address.Port() == "" {
		t.Fatal("Miniflare did not start a local TLS listener")
	}
	return &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != target.Hostname()+":443" {
				return nil, fmt.Errorf("non-fixture network request")
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", address.Host)
		},
	}
}
