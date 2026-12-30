// SPDX-License-Identifier: BSD-2-Clause
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The acceptance suite, which imports divbast/ci's harness and contract
// suite, and the rest of test/, in a module of their own, so that the root
// module, the image's own Go code, takes only the package supervise from
// divbast/ci.
module github.com/divbast/seerr-oci-image/test

go 1.27.4

require (
	github.com/divbast/ci v0.0.0-00010101000000-000000000000
	github.com/divbast/seerr-oci-image v0.0.0-00010101000000-000000000000
)

// The root module, whose program package names the stop bound the suite
// holds PID 1 to. go mod tidy reads its go.mod through this, so it raises
// each module both require to at least the root's version
replace github.com/divbast/seerr-oci-image => ../

// The harness and the contract suite, from the checkout of divbast/ci that
// just setup makes at the commit the workflows pin
replace github.com/divbast/ci => ../.ci
