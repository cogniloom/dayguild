# Dayguild push relay

Build the image from this directory. The server runs as UID/GID 10001, listens on port 8787 and requires no writable application directory. Attach it only to the private gateway network and an outbound network. Keep the port off public ingress. Mount credential files read-only, readable by UID 10001. Restart after rotation. All providers are optional. A provider with missing settings returns HTTP 503. Invalid partial credentials stop startup.

| Setting | Purpose |
| --- | --- |
| PUSH_TOKEN_FILE | Required file containing a random, printable bearer token of 32 to 512 characters shared with the Dayguild gateway |
| PUSH_PUBLIC_KEY_FILE | Unpadded base64url VAPID public point shared with the subscribing web client. PUSH_PUBLIC_KEY is an alternative |
| PUSH_PRIVATE_KEY_FILE | Unpadded base64url VAPID private scalar, accessible only to the relay |
| PUSH_SUBJECT | Operator contact in mailto URI form |
| APNS_KEY_FILE | Apple team private signing key in p8 PEM format |
| APNS_KEY_ID and APNS_TEAM_ID | Ten-character identifiers for that key and team |
| APNS_TOPIC | App bundle identifier, typically com.teraniq.dayguild |
| APNS_SANDBOX | Set to 1 only for Apple development credentials. Production is the default |
| FCM_CREDENTIALS_FILE | Restricted Firebase service account JSON with permission to send FCM messages |

Use GET /healthz for process health. Submit POST /send with an Authorization Bearer token and Content-Type application/json. Limit requests to 16 KiB. Web clients supply platform web, endpoint and keys.auth and keys.p256dh. Accepted browser hosts are fcm.googleapis.com, updates.push.services.mozilla.com, push.services.mozilla.com and subdomains of push.apple.com and notify.windows.com over HTTPS. Outbound redirects are disabled. Native clients supply platform ios or android and token. Each native environment should use its own relay configuration.

The relay ignores caller-supplied title and body. Web and APNs notifications use generic text. FCM receives a notice event only. Recipients open their own notification list. The service keeps short-lived provider authorizations in memory and stores no recipient data. Keep tokens and endpoints out of logs. POST returns 204 on provider acceptance, 410 for an expired subscription, 429 for throttling, 503 for an unavailable channel and 502 for other delivery failures. Provider acceptance does not guarantee delivery.

Run `npm ci --ignore-scripts` and `node test.mjs` to exercise simulated delivery with ephemeral signing keys and real Web Push payload encryption. Tests do not contact providers.
