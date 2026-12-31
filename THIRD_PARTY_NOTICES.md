# Third-Party Notices

This file records known third-party software used by the server. It is not yet a complete generated software bill of materials; the dependency inventory must be updated when dependencies are added or changed.

## modernc.org/sqlite

- Pinned version: `v1.64.0` (see `go.mod`).
- Purpose: pure-Go SQLite driver.
- License: BSD 3-Clause.
- Project: https://gitlab.com/cznic/sqlite
- Package documentation and license information: https://pkg.go.dev/modernc.org/sqlite

## SQLite

The driver includes SQLite source code, which is in the public domain. The driver project maintains notices for SQLite and its other bundled components in its own distribution. Consult the pinned driver's upstream license and third-party notice files when preparing a redistributable binary.

## Important

The Apache License 2.0 in this repository covers this project's own work. It does not replace or override the licenses of third-party dependencies. Before publishing a release binary, generate and review a complete dependency/license inventory, including transitive dependencies and any bundled source.
