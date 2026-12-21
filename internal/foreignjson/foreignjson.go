// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

// Package foreignjson holds the options for reading JSON that this module
// did not write, as an issuer's or a provider's answer. The packages at the
// module root import nothing from here and declare the same options where
// they read such a document.
package foreignjson

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// Options accept a repeated member name, invalid UTF-8, and any letter
// case in a member name, as most readers of JSON do, so a document that
// works elsewhere is not refused here.
var Options = json.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
	json.MatchCaseInsensitiveNames(true),
)
