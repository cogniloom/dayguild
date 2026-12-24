# Dayguild sun

Edit `branding/sun.svg`, then regenerate the checked-in assets from the Dayguild directory. The generator runs offline on Linux with Go, a C compiler and the runtime libraries librsvg 2.46+, Cairo, GObject and libwebp. Debian packages include `librsvg2-2`, `libcairo2`, `libglib2.0-0t64` and `libwebp7`.

```sh
CGO_ENABLED=1 go run scripts/icons.go
CGO_ENABLED=1 go run scripts/icons.go -check
```

The check compares each generated file byte-for-byte. Use the same library and Go versions for release checks. The web and marketing directories include sun aliases for historical image URLs. App icons have an opaque paper background. Android adaptive launchers use separate foreground and background layers. The macOS ICNS and Linux PNG are bundled when building Dayguild Connect with `cmd/dayguild-worker/package.py`. Rebuild distributions after regenerating the icons.

Dawn’s greeting uses the first cell of the original 3×2 PNG sheet. After changing the portrait sheet, copy the file unchanged.

```sh
cp web/public/assets/dawn-states.png marketing/assets/dawn-states.png
```

Dawn’s menu symbol is `web/public/assets/dawn-icon.svg`. The LoomLedger invitation uses `web/public/assets/dawn-brain.png`.
