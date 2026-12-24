import http from "node:http";
import http2 from "node:http2";
import {
  createECDH,
  createHash,
  createPrivateKey,
  sign,
  timingSafeEqual,
} from "node:crypto";
import { readFileSync } from "node:fs";
import { pathToFileURL } from "node:url";
import webpush from "web-push";

const file = (path) => (path ? readFileSync(path, "utf8").trim() : "");
const digest = (value) => createHash("sha256").update(value).digest();
const b64 = (obj) => Buffer.from(JSON.stringify(obj)).toString("base64url");
const seconds = () => Math.floor(Date.now() / 1000);
const notification = {
  title: "Dayguild",
  body: "You have a new notification.",
};
const payload = JSON.stringify({ ...notification, url: "/#notifications" });
const allowed = new Set([
  "fcm.googleapis.com",
  "updates.push.services.mozilla.com",
  "push.services.mozilla.com",
  "web.push.apple.com",
]);
const validBytes = (s, n) =>
  typeof s === "string" &&
  /^[A-Za-z0-9_-]+={0,2}$/.test(s) &&
  Buffer.from(s, "base64url").length === n;

export function configuration(env) {
  const token = file(env.PUSH_TOKEN_FILE);
  if (!/^[\x21-\x7e]{32,512}$/.test(token))
    throw Error("Missing or invalid relay token");
  const config = { token: digest(token) };
  const publicKey = file(env.PUSH_PUBLIC_KEY_FILE) || env.PUSH_PUBLIC_KEY;
  if (publicKey || env.PUSH_PRIVATE_KEY_FILE) {
    const privateKey = file(env.PUSH_PRIVATE_KEY_FILE);
    const key = createECDH("prime256v1");
    key.setPrivateKey(Buffer.from(privateKey, "base64url"));
    if (
      key.getPublicKey().toString("base64url") !== publicKey ||
      !/^mailto:[^\s@]+@[^\s@]+$/.test(env.PUSH_SUBJECT || "")
    )
      throw Error("Invalid VAPID settings");
    config.web = { subject: env.PUSH_SUBJECT, publicKey, privateKey };
  }
  if (env.APNS_KEY_FILE) {
    if (
      ![env.APNS_KEY_ID, env.APNS_TEAM_ID].every((x) =>
        /^[A-Z0-9]{10}$/.test(x || ""),
      ) ||
      !/^[\w.-]{3,180}$/.test(env.APNS_TOPIC || "")
    )
      throw Error("Invalid APNs settings");
    config.ios = {
      key: createPrivateKey(file(env.APNS_KEY_FILE)),
      kid: env.APNS_KEY_ID,
      iss: env.APNS_TEAM_ID,
      topic: env.APNS_TOPIC,
      sandbox: env.APNS_SANDBOX === "1",
    };
  }
  if (env.FCM_CREDENTIALS_FILE) {
    const { project_id, client_email, private_key } = JSON.parse(
      file(env.FCM_CREDENTIALS_FILE),
    );
    if (!/^[a-z][a-z0-9-]{4,62}$/.test(project_id || "") || !client_email)
      throw Error("Invalid FCM settings");
    config.android = {
      project: project_id,
      email: client_email,
      key: createPrivateKey(private_key),
    };
  }
  return config;
}

function jwt(header, claims, key) {
  const data = b64(header) + "." + b64(claims);
  return (
    data +
    "." +
    sign("sha256", Buffer.from(data), {
      key,
      dsaEncoding: "ieee-p1363",
    }).toString("base64url")
  );
}

async function post(url, body, headers) {
  const response = await fetch(url, {
    method: "POST",
    headers,
    body,
    redirect: "error",
    signal: AbortSignal.timeout(8000),
  });
  return {
    status: response.status,
    data: await response.json().catch(() => ({})),
  };
}

function apple(host, headers, data) {
  return new Promise((resolve, reject) => {
    const client = http2.connect("https://" + host);
    const timer = setTimeout(() => done(Error("timeout")), 8000);
    function done(error, status) {
      clearTimeout(timer);
      client.destroy();
      if (error) reject(error);
      else resolve({ status });
    }
    client.on("error", done);
    const stream = client.request(headers);
    let status;
    stream.on("response", (h) => {
      status = h[":status"];
    });
    stream.on("error", done);
    stream.on("end", () => done(null, status));
    stream.resume();
    stream.end(data);
  });
}

function validWeb(message) {
  if (
    typeof message.endpoint !== "string" ||
    message.endpoint.length > 4096 ||
    !validBytes(message.keys?.auth, 16) ||
    !validBytes(message.keys?.p256dh, 65)
  )
    return false;
  let url;
  try {
    url = new URL(message.endpoint);
  } catch {
    return false;
  }
  return (
    (allowed.has(url.hostname) ||
      url.hostname.endsWith(".push.apple.com") ||
      url.hostname.endsWith(".notify.windows.com")) &&
    url.origin === "https://" + url.hostname &&
    !url.username &&
    !url.password &&
    !url.hash &&
    url.pathname.length > 1 &&
    message.endpoint.startsWith(url.origin + "/") &&
    url.href === message.endpoint
  );
}

const provider = {
  apple,
  post,
  web: webpush.generateRequestDetails.bind(webpush),
  async webPost(request) {
    const response = await fetch(request.endpoint, {
      method: "POST",
      body: request.body,
      headers: request.headers,
      redirect: "error",
      signal: AbortSignal.timeout(8000),
    });
    await response.body?.cancel();
    return { status: response.status };
  },
};

export function relay(config, io = provider) {
  let appleToken, googleToken;
  async function firebase(auth) {
    if (googleToken && googleToken.until > seconds() + 60)
      return googleToken.value;
    const endpoint = "https://oauth2.googleapis.com/token";
    const iat = seconds();
    const assertion = jwt(
      { alg: "RS256", typ: "JWT" },
      {
        iss: auth.email,
        scope: "https://www.googleapis.com/auth/firebase.messaging",
        aud: endpoint,
        iat,
        exp: iat + 3600,
      },
      auth.key,
    );
    const response = await io.post(
      endpoint,
      new URLSearchParams({
        grant_type: "urn:ietf:params:oauth:grant-type:jwt-bearer",
        assertion,
      }),
      { "content-type": "application/x-www-form-urlencoded" },
    );
    if (response.status !== 200 || !response.data?.access_token)
      throw Error("FCM authorization failed");
    googleToken = {
      value: response.data.access_token,
      until: iat + Math.min(Number(response.data.expires_in), 3600),
    };
    return googleToken.value;
  }
  async function deliver(message) {
    const { platform, token } = message;
    if (!["ios", "android", "web"].includes(platform)) return 400;
    const auth = config[platform];
    if (!auth) return 503;
    let result;
    if (platform === "web") {
      if (!validWeb(message)) return 400;
      const {
        endpoint,
        keys: { auth: secret, p256dh },
      } = message;
      let req;
      try {
        req = io.web({ endpoint, keys: { auth: secret, p256dh } }, payload, {
          TTL: 300,
          vapidDetails: auth,
        });
      } catch {
        return 400;
      }
      if (req.endpoint !== endpoint) return 400;
      result = await io.webPost(req);
      if (result.status === 404) return 410;
    } else if (platform === "ios") {
      if (typeof token !== "string" || !/^[a-f0-9]{64}$/.test(token))
        return 400;
      const iat = seconds();
      if (!appleToken || appleToken.until <= iat)
        appleToken = {
          until: iat + 2400,
          value: jwt(
            { alg: "ES256", kid: auth.kid },
            { iss: auth.iss, iat },
            auth.key,
          ),
        };
      result = await io.apple(
        auth.sandbox ? "api.sandbox.push.apple.com" : "api.push.apple.com",
        {
          ":method": "POST",
          ":path": "/3/device/" + token,
          authorization: "bearer " + appleToken.value,
          "apns-topic": auth.topic,
          "apns-push-type": "alert",
          "apns-expiration": String(iat + 300),
        },
        JSON.stringify({ aps: { alert: notification, sound: "default" } }),
      );
    } else {
      if (typeof token !== "string" || !/^[\w:.~-]{16,4096}$/.test(token))
        return 400;
      const access = await firebase(auth);
      result = await io.post(
        "https://fcm.googleapis.com/v1/projects/" +
          auth.project +
          "/messages:send",
        JSON.stringify({
          message: {
            token,
            data: { event: "notice" },
            android: { ttl: "300s" },
          },
        }),
        {
          authorization: "Bearer " + access,
          "content-type": "application/json",
        },
      );
      if (result.status === 401) googleToken = null;
      if (
        result.data?.error?.details?.some(
          (item) => item.errorCode === "UNREGISTERED",
        )
      )
        return 410;
    }
    if (result.status === 410 || result.status === 429) return result.status;
    return result.status >= 200 && result.status < 300 ? 204 : 502;
  }
  let active = 0;
  return async function handle(request, response) {
    function end(code) {
      response.writeHead(code, { "Cache-Control": "no-store" });
      response.end();
    }
    if (request.url === "/healthz" && request.method === "GET") return end(200);
    if (request.url !== "/send" || request.method !== "POST") return end(404);
    const header = request.headers.authorization || "";
    if (
      !header.startsWith("Bearer ") ||
      !timingSafeEqual(config.token, digest(header.slice(7)))
    )
      return end(401);
    if (request.headers["content-type"]?.split(";")[0] !== "application/json")
      return end(415);
    if (active >= 32) return end(429);
    active++;
    try {
      let size = 0;
      const chunks = [];
      for await (const chunk of request) {
        size += chunk.length;
        if (size > 16384) return end(413);
        chunks.push(chunk);
      }
      let message;
      try {
        message = JSON.parse(Buffer.concat(chunks).toString());
      } catch {
        return end(400);
      }
      if (!message || typeof message !== "object") return end(400);
      end(await deliver(message));
    } catch {
      end(502);
    } finally {
      active--;
    }
  };
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  let config;
  try {
    config = configuration(process.env);
  } catch {
    // Parser errors can include fragments of credentials.
    console.error("Invalid push relay configuration.");
    process.exit(1);
  }
  http
    .createServer(
      { requestTimeout: 12000, headersTimeout: 10000 },
      relay(config),
    )
    .listen(8787, "0.0.0.0");
}
