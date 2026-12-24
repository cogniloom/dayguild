# Third-party notices

Dayguild’s [Apache License 2.0](LICENSE) covers its own code. The following components retain their upstream terms.

## Strata

Dayguild incorporates code from Strata. Retain the original [MIT copyright and permission notice](licenses/Strata-MIT.txt) with copies or substantial portions of that code.

## Comparison logos

The product logos in `marketing/assets/tools/` identify the products discussed on the comparison pages. They are excluded from Dayguild’s Apache license. The respective owners retain their rights in these marks and artwork. Their appearance does not imply endorsement or affiliation.

## Vendored source

- [SQLCipher](https://github.com/sqlcipher/sqlcipher) Community 4.5.7 includes SQLite 3.45.3. Copyright (c) 2008-2020 Zetetic LLC. The compressed amalgamation and header are in `vendor/sqlcipher/`. Retain the [license and disclaimer](vendor/sqlcipher/LICENSE) in source distributions and reproduce them in documentation or other materials accompanying binaries that include SQLCipher.
- [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) v0.35.0 provides Windows APIs. Copyright 2009 The Go Authors. See the [BSD license](vendor/golang.org/x/sys/LICENSE) and [patent grant](vendor/golang.org/x/sys/PATENTS). Include the license and disclaimer with binaries that use this code.

## Web fonts

The WOFF2 fonts use the SIL Open Font License 1.1. Keep the corresponding copyright notices and license texts with the fonts.

- [Inter](https://github.com/rsms/inter) 4.001 is packaged as `strata-font.woff2`. Copyright 2016 The Inter Project Authors. [Inter license](web/public/assets/strata-font-LICENSE.txt)
- [Source Serif 4](https://github.com/adobe-fonts/source-serif) 4.004 is packaged as `source-serif-normal.woff2` and `source-serif-italic.woff2`. © 2014 - 2021 Adobe Systems Incorporated, with Reserved Font Name ‘Source’. [Source Serif license](web/public/assets/source-serif-LICENSE.txt)

## Separately supplied components

Dayguild Connect packages include the Go runtime and use separately supplied [OpenAI Codex](https://github.com/openai/codex) archives. The packaging directory contains the [Go license](cmd/dayguild-worker/LICENSE-Go.txt) and [Codex license](cmd/dayguild-worker/LICENSE-Codex.txt). Windows packages also include [ripgrep](https://github.com/BurntSushi/ripgrep) from the Codex archive. Preserve the applicable upstream notices for each packaged executable.

The push service installs `web-push` and its dependencies separately. Consult the license files in the installed packages when distributing a built service.
