# Dayguild mobile apps

Production is the default for both platforms, including debug builds. Choose staging at build time. Each build accepts only its own app and sign-in origins inside the web view.

| Build | App | Sign-in and passkeys | Bundle ID and Android package |
| --- | --- | --- | --- |
| Production | https://app.dayguild.com | https://accounts.dayguild.com | `com.teraniq.dayguild` |
| Staging | https://app.dev.teraniq.com | https://accounts.dev.teraniq.com | `com.teraniq.dayguild.staging` |

Remove legacy staging installations using the production identifier before installing the new builds. Separate identifiers keep cookies, preferences and notification registrations apart. Use separate signing identities and push projects for each environment.

The public website (https://dayguild.com) and external services stay outside the native bridge and embedded browser. Navigation stays inside the same web view for first-party SSO redirects and session cookies. User-activated external HTTPS links open in the system browser. Native links accept the app's root path with an optional fragment and no query. Tapping a notification opens `/#notifications` and never navigates to a URL supplied in push data.

The native bridge accepts commands only from the main app origin. On authenticated startup `web/src/guild-native.ts` sends the current user ID. Tapping Enable in Notifications requests OS permission. The native client passes the platform, device token, remove flag and expected user ID to the page's authenticated callback. That callback checks the ID and calls `POST /guild/native` through the normal CSRF-protected session. The worker token, API key and Codex session are never part of this bridge. Revocation is best effort when a session expires or the device loses connectivity. The relay should expire invalid registrations, reassign a token uniquely on re-enrollment, and send generic alerts without project data.

## Domain configuration

Use the production templates in `associations/` and staging templates in `associations/staging/`. Replace the Apple Team ID and Android SHA-256 signing certificate fingerprint in deployment copies with the matching environment’s values.

Serve the templates as HTTPS JSON without redirects or authentication under `/.well-known/apple-app-site-association` and `/.well-known/assetlinks.json`. On the app host retain only `applinks` and `handle_all_urls`. On the identity host retain only `webcredentials` and `get_login_creds`. Use the selected sign-in hostname as the WebAuthn relying party ID. Keep strict origin validation. Confirm the exact browser origin in signed device tests. An unsupported web view or missing domain association can prevent passkey sign-in. Keep the existing hosted sign-in recovery options available.

## iOS

1. On a Mac install Xcode and XcodeGen. From `mobile/ios` run `xcodegen generate` then `open Dayguild.xcodeproj`. Choose scheme `Dayguild` for production or `DayguildStaging` for staging. Select the signing team and provision Associated Domains and Push Notifications. Debug uses development APNs and Release uses production.
2. Build the simulator target using `xcodebuild -project Dayguild.xcodeproj -scheme Dayguild -sdk iphonesimulator -destination 'generic/platform=iOS Simulator' CODE_SIGNING_ALLOWED=NO build`. For staging substitute `-scheme DayguildStaging`. Run the app from Xcode on a simulator for navigation tests and a signed physical device for passkeys and real APNs.
3. Configure the relay with a matching APNs topic, environment and provider credential. Keep signing keys on the relay. The application registers after opt-in and again when it becomes active. Test denial and re-enablement in Settings.

## Android

1. Install Android Studio, JDK 17, Android SDK 36 and Gradle 8.11.1. Open `mobile/android` or run `gradle :app:assembleDebug` there and install with `adb install -r app/build/outputs/apk/debug/app-debug.apk`. To build staging, run `gradle -PdayguildEnvironment=staging :app:assembleDebug` instead. Both commands write the same output path. Use a current Android System WebView supporting Web Authentication and a device with Play Services. The app can launch without Firebase configuration.
2. To enable push, register the Android app in a dedicated Firebase project for the chosen environment and place the generated `google-services.json` in `mobile/android/app/` before building. Keep Firebase service credentials on the relay. FCM auto-init stays disabled until opt-in. Prefer data-only messages to the app service with a generic event. Token refresh syncs on the active page or on next authenticated foreground.
3. Run `gradle :app:signingReport` and confirm the installed build's signing fingerprint matches the selected host’s Digital Asset Links. Verify association with `adb shell pm get-app-links com.teraniq.dayguild`. Append `.staging` to the package name for staging. Test with and without notification permission on Android 13+.

## Android builds and offline checks

With Docker BuildKit and access to the Android and Gradle dependencies, run the following from `mobile/` to build both debug APKs without Firebase configuration and verify the app links, package identifiers and embedded origins.

```sh
docker build -f android/Dockerfile.check --output type=local,dest=/tmp/dayguild-apks android
docker build -f android/Dockerfile.check --build-arg DAYGUILD_ENVIRONMENT=staging --output type=local,dest=/tmp/dayguild-apks android
python3 check.py --production-apk /tmp/dayguild-apks/Dayguild-production-debug.apk --staging-apk /tmp/dayguild-apks/Dayguild-staging-debug.apk
```

## Acceptance checks

* Confirm each build opens only its own app links. The other environment must never be able to invoke its bridge or receive its push token.

* Confirm the app navigates through staging SSO, creates and reuses a passkey on supported devices, returns to Dayguild and survives process restart. Try a canceled sign-in and a revoked session.
* Confirm subframes, SSO pages, lookalike domains, nonstandard ports, HTTP, file URLs and custom schemes cannot invoke native registration. Exercise normal back navigation and an offline launch.
* Confirm there is no permission prompt before Enable. Inspect registration metadata on the staging server without logging tokens. Test denial, later opt-in, token replacement, notification tap, Disable and sign-out. Verify an old account gets no alerts after a different user signs in. Repeat with network loss and confirm expired registrations are removed.
* Execute `python3 mobile/check.py` from the Dayguild root for the offline file and bridge contract checks. This checks project metadata and source agreement. Native compilation, signed device tests and delivery require the platform toolchains and configured staging services.
