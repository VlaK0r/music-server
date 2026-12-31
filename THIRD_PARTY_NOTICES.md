# Third-Party Notices

This file records known third-party software used by the server. It is not yet a complete generated software bill of materials; generate and review a full transitive dependency/license inventory before every redistributable release.

## modernc.org/sqlite

- Pinned version: `v1.64.0` (see `go.mod`).
- Purpose: pure-Go SQLite driver.
- License: BSD 3-Clause.
- Project: https://gitlab.com/cznic/sqlite
- Package documentation and license information: https://pkg.go.dev/modernc.org/sqlite

## go.senan.xyz/taglib

- Pinned version: `v0.15.1` (see `go.mod`).
- Purpose: read audio tags, technical properties, and embedded artwork using TagLib through an embedded WebAssembly binary; no CGO required.
- License: GNU Lesser General Public License v2.1 (LGPL-2.1).
- Upstream: https://github.com/sentriz/go-taglib
- Go package: https://pkg.go.dev/go.senan.xyz/taglib
- The wrapper bundles TagLib 2.1.1. Preserve the wrapper's and bundled TagLib's upstream license and notice files when distributing the binary.

## github.com/tetratelabs/wazero (transitive)

- Version: pinned transitively by `go.senan.xyz/taglib` in the generated `go.sum`.
- Purpose: WebAssembly runtime used by the TagLib wrapper.
- License: Apache License 2.0.
- Project: https://github.com/tetratelabs/wazero

## golang.org/x/crypto

- Pinned version: `v0.62.0` (see `go.mod`).
- Purpose: Argon2id password hashing for the initial owner account.
- License: BSD 3-Clause.
- Project: https://github.com/golang/crypto

## SQLite

The driver includes SQLite source code, which is in the public domain. The driver project maintains notices for SQLite and its other bundled components in its own distribution. Consult the pinned driver's upstream license and third-party notice files when preparing a redistributable binary.

## Important

The Apache License 2.0 in this repository covers this project's own work. It does not replace or override the licenses of third-party dependencies. Before publishing a release binary, generate and review a complete dependency/license inventory, including transitive dependencies and bundled source. The presence of Apache-2.0 project code does not convert an LGPL dependency to Apache-2.0; comply with each dependency's own distribution terms.
