package routes

import (
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/presentation/http/middleware"
)

const (
	// defaultBodyCap is the body limit of every route not in bodyCaps, and the most a
	// multipart form keeps in memory.
	defaultBodyCap int64 = 1 << 20 // 1 MiB

	// Signed-in JSON: page saves, node create and update, editor previews, templates.
	editorJSONBodyCap int64 = 10 << 20 // 10 MiB
	// Up to five base64 images in one body.
	base64ImageBodyCap int64 = 25 << 20 // 25 MiB
	// A text file whose service limit is 2 MiB, plus its JSON encoding.
	textFileBodyCap int64 = 3 << 20 // 3 MiB
	// The extend upload service's own 512 MiB cap plus multipart overhead; the service
	// still enforces 512 MiB while it streams.
	extendUploadBodyCap int64 = 513 << 20
	// Shopify product webhooks with many variants; Shopify publishes no maximum.
	shopifyWebhookBodyCap int64 = 5 << 20 // 5 MiB

	raisedBodyReadWindow = 5 * time.Minute
	uploadReadWindow     = 60 * time.Minute
)

// bodyCaps lists every route whose body may be larger than defaultBodyCap, keyed by
// method and route pattern as BodyLimit looks them up. TestBodyCapTableMatchesRoutes
// checks each key against the router, so a renamed route cannot fall back to the default.
var bodyCaps = map[string]middleware.BodyCap{
	// Base64 images.
	"PUT /api/v1/config/brand":            {Max: base64ImageBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/images/og":        {Max: base64ImageBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/files/create":     {Max: base64ImageBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/resources/create": {Max: base64ImageBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/resources/:id":     {Max: base64ImageBodyCap, ReadDeadline: raisedBodyReadWindow},

	// Signed-in JSON.
	"POST /api/v1/nodes/menus/create":                   {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/menus/:id":                       {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/panes/bulk":                     {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/storyfragments/create":          {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/storyfragments/:id/complete":     {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/tractstacks/create":             {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/tractstacks/:id":                 {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/beliefs/create":                 {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/beliefs/:id":                     {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/nodes/epinets/create":                 {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/nodes/epinets/:id":                     {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/transcripts/:id/edits":                 {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/recipes/templates/:category/:name":    {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/emails/templates/:category/:template": {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/emails/preview":                       {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/tailwind/classes":                     {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/tailwind/update":                      {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"PUT /api/v1/config/advanced":                       {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/fragments/preview":                    {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/fragments/ast-preview":                {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/fragments/ast-check":                  {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},

	// A first draft: a section handed over, a pane made of it, and a whole draft brought.
	"POST /api/v1/builds":                {Max: textFileBodyCap},
	"PUT /api/v1/builds/:id/panes/:pane": {Max: textFileBodyCap},
	"PUT /api/v1/builds/:id/pages/:page": {Max: editorJSONBodyCap, ReadDeadline: raisedBodyReadWindow},
	"POST /api/v1/suitcases":             {Max: 11 << 20, ReadDeadline: raisedBodyReadWindow},

	// A font of up to 2 MiB, plus the form around it.
	"POST /api/v1/config/fonts/upload": {Max: textFileBodyCap},

	// Text files with a 2 MiB service limit.
	"PUT /api/v1/extend/custom-css":  {Max: textFileBodyCap},
	"PUT /api/v1/extend/assets/file": {Max: textFileBodyCap},
	"PUT /api/v1/extend/source/file": {Max: textFileBodyCap},

	"POST /api/v1/extend/assets/upload": {Max: extendUploadBodyCap, ReadDeadline: uploadReadWindow},

	"POST /api/v1/hooks/shopify": {Max: shopifyWebhookBodyCap},
}
