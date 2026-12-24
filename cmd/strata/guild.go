package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cogniloom/dayguild/internal/core"
	"github.com/cogniloom/dayguild/internal/guild"
	"github.com/cogniloom/dayguild/internal/mail"
	"github.com/cogniloom/dayguild/web"
)

func guildSecret(name string) (string, error) {
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return "", nil
	}
	b, e := os.ReadFile(path)
	if e != nil || len(b) > 8192 {
		return "", fmt.Errorf("could not load %s", name)
	}
	value := strings.TrimSpace(string(b))
	if len(value) < 32 {
		return "", fmt.Errorf("invalid %s", name)
	}
	return value, nil
}

// An explicitly empty origin disables the integration, including during migration.
func remberoOrigin() string {
	if origin, ok := os.LookupEnv("REMBERO_ORIGIN"); ok {
		return origin
	}
	return os.Getenv("LOOMLEDGER_ORIGIN")
}

func runGuild(data string) error {
	value, e := guildSecret("DAYGUILD_MASTER_KEY")
	if e != nil {
		return e
	}
	key, e := hex.DecodeString(value)
	if e != nil || len(key) != 32 {
		return errors.New("set DAYGUILD_MASTER_KEY_FILE to a protected 32-byte hexadecimal key")
	}
	c := guild.Config{Data: data, Key: key, Origin: os.Getenv("DAYGUILD_ORIGIN"), Accounts: os.Getenv("DAYGUILD_ACCOUNTS_ORIGIN"), Ledger: remberoOrigin(), Downloads: os.Getenv("DAYGUILD_DOWNLOADS"), PushURL: os.Getenv("PUSH_URL"), PushKey: os.Getenv("PUSH_PUBLIC_KEY"), Limits: core.GuildLimits{Portfolios: 1, Projects: 5, Guests: 3}, MaxOpen: 24}
	for name, ptr := range map[string]*int{"DAYGUILD_BETA_PORTFOLIOS": &c.Limits.Portfolios, "DAYGUILD_BETA_PROJECTS": &c.Limits.Projects, "DAYGUILD_BETA_GUESTS": &c.Limits.Guests, "DAYGUILD_MAX_OPEN": &c.MaxOpen} {
		if v := os.Getenv(name); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 256 {
				return fmt.Errorf("invalid %s", name)
			}
			*ptr = n
		}
	}
	if c.HostToken, e = guildSecret("DAYGUILD_HOST_TOKEN"); e != nil {
		return e
	}
	if c.PushToken, e = guildSecret("PUSH_TOKEN"); e != nil {
		return e
	}
	if os.Getenv("PUSH_PUBLIC_KEY_FILE") != "" {
		if c.PushKey, e = guildSecret("PUSH_PUBLIC_KEY"); e != nil {
			return e
		}
	}
	if c.PushURL != "" && c.PushToken == "" {
		return errors.New("missing push relay credential")
	}
	if proxy := os.Getenv("DAYGUILD_TRUSTED_PROXY"); proxy != "" {
		if _, c.TrustedProxy, e = net.ParseCIDR(proxy); e != nil {
			return e
		}
	}
	if c.Assets, e = fs.Sub(web.Assets, "public"); e != nil {
		return e
	}
	sender, e := mail.FromEnvironment()
	if e != nil {
		return e
	}
	if sender != nil {
		c.Mail = sender
	}
	gateway, e := guild.New(c)
	if e != nil {
		return e
	}
	defer gateway.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	srv := &http.Server{Addr: env("STRATA_LISTEN", "127.0.0.1:7080"), Handler: gateway, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32768, BaseContext: func(net.Listener) context.Context { return ctx }}
	listener, e := net.Listen("tcp", srv.Addr)
	if e != nil {
		return e
	}
	return serve(ctx, srv, listener, 12*time.Second)
}
