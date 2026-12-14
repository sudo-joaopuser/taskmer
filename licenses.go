// Package taskmer holds the licenses that go inside the program.
package taskmer

import _ "embed"

// License is the license of Taskmer.
//
//go:embed LICENSE
var License string

// ThirdParty has the licenses of the code that Taskmer is built with. It is
// written by scripts/licenses.sh.
//
//go:embed THIRD_PARTY_LICENSES.txt
var ThirdParty string
