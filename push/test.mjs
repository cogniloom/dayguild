import test from "node:test";
import assert from "node:assert/strict";
import { createECDH, randomBytes, generateKeyPairSync } from "node:crypto";
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { Readable } from "node:stream";
import webpush from "web-push";
import { configuration, relay } from "./server.mjs";

const bearer = randomBytes(32).toString("hex");
const dir = mkdtempSync(tmpdir() + "/push-");
function file(name, value) {
  writeFileSync(dir + "/" + name, value, { mode: 0o600 });
  return dir + "/" + name;
}
const env = { PUSH_TOKEN_FILE: file("token", bearer) };
test.after(() => rmSync(dir, { recursive: true, force: true }));

async function send(handler, message, token = bearer) {
  const request = Readable.from([Buffer.from(JSON.stringify(message))]);
  request.url = "/send";
  request.method = "POST";
  request.headers = {
    authorization: "Bearer " + token,
    "content-type": "application/json",
  };
  let status;
  await handler(request, {
    writeHead(code) {
      status = code;
    },
    end() {},
  });
  return status;
}

test("relay authorization, limits and optional providers", async () => {
  const service = relay(configuration(env));
  assert.equal(await send(service, {}, "incorrect"), 401);
  assert.equal(await send(service, {}), 400);
  assert.equal(await send(service, { body: "a".repeat(20000) }), 413);
  for (const platform of ["web", "android", "ios"])
    assert.equal(await send(service, { platform }), 503);
});

test("Web Push encrypts generic payload and confines destinations", async () => {
  const keys = webpush.generateVAPIDKeys();
  const config = configuration({
    ...env,
    PUSH_PUBLIC_KEY_FILE: file("public", keys.publicKey),
    PUSH_PRIVATE_KEY_FILE: file("private", keys.privateKey),
    PUSH_SUBJECT: "mailto:ops@example.org",
  });
  let request, content;
  const service = relay(config, {
    web(subscription, data, options) {
      content = data;
      return webpush.generateRequestDetails(subscription, data, options);
    },
    async webPost(req) {
      request = req;
      return { status: 201 };
    },
  });
  const receiver = createECDH("prime256v1");
  receiver.generateKeys();
  const message = {
    platform: "web",
    body: "private text",
    endpoint: "https://fcm.googleapis.com/fcm/send/random",
    keys: {
      auth: randomBytes(16).toString("base64url"),
      p256dh: receiver.getPublicKey().toString("base64url"),
    },
  };
  for (const endpoint of [
    "https://localhost/a",
    "http://fcm.googleapis.com/a",
    "https://fcm.googleapis.com:443/a",
    "https://fcm.googleapis.com.invalid/a",
    "https://foo@fcm.googleapis.com/a",
  ])
    assert.equal(await send(service, { ...message, endpoint }), 400);
  assert.equal(request, undefined);
  assert.equal(await send(service, message), 204);
  assert.equal(JSON.parse(content).url, "/#notifications");
  assert.equal(content.includes("private text"), false);
  assert.equal(request.body.includes("Dayguild"), false);
  assert.equal(request.headers["Content-Encoding"], "aes128gcm");
});

test("native sends use fixed hosts and contain no user-supplied text", async () => {
  function key(type, options) {
    return generateKeyPairSync(type, options).privateKey.export({
      format: "pem",
      type: "pkcs8",
    });
  }
  const config = configuration({
    ...env,
    APNS_KEY_FILE: file("apns", key("ec", { namedCurve: "prime256v1" })),
    APNS_TEAM_ID: "A123456789",
    APNS_KEY_ID: "B123456789",
    APNS_TOPIC: "com.teraniq.dayguild",
    APNS_SANDBOX: "1",
    FCM_CREDENTIALS_FILE: file(
      "fcm",
      JSON.stringify({
        project_id: "app-test",
        private_key: key("rsa", { modulusLength: 2048 }),
        client_email: "example@example.org",
      }),
    ),
  });
  const requests = [];
  const service = relay(config, {
    async apple(...args) {
      requests.push(args);
      return { status: 410 };
    },
    async post(...args) {
      requests.push(args);
      return { status: 200, data: { access_token: "test", expires_in: 3600 } };
    },
  });
  assert.equal(
    await send(service, { platform: "ios", token: "not-a-token" }),
    400,
  );
  assert.equal(
    await send(service, {
      platform: "ios",
      token: "a".repeat(64),
      title: "private text",
    }),
    410,
  );
  assert.equal(requests[0][0], "api.sandbox.push.apple.com");
  assert.equal(requests[0][2].includes("private text"), false);
  const message = {
    platform: "android",
    token: "a".repeat(128),
    title: "private text",
  };
  assert.equal(await send(service, message), 204);
  assert.equal(await send(service, message), 204);
  assert.equal(requests.length, 4);
  assert.equal(requests[1][0], "https://oauth2.googleapis.com/token");
  assert.equal(
    requests[2][0],
    "https://fcm.googleapis.com/v1/projects/app-test/messages:send",
  );
  assert.deepEqual(JSON.parse(requests[2][1]).message.data, {
    event: "notice",
  });
});
