package web

import _ "embed"

// SDK holds the embedded minified litecount browser script served at GET <API_PREFIX>/sdk.js.
// Source lives in web/sdk.js and web/sdk.min.js is generated via `make sdk`.
//
//go:embed sdk.min.js
var SDK []byte
