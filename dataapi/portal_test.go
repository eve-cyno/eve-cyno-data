package dataapi_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/catalog"
	"eve-cyno.dev/go/data/dataapi"
)

func portalAPI(t *testing.T) *dataapi.API {
	t.Helper()
	cfg := publicConfig()
	cfg.PublicURL = "https://data.example.test"
	return newAPI(t, cfg)
}

var (
	scriptTagRE = regexp.MustCompile(`<script\b[^>]*>`)
	handlerRE   = regexp.MustCompile(`\son[a-z]+\s*=`)
	assetRE     = regexp.MustCompile(`(?:href|src)="(/assets/[^"]+)"`)
)

// GET / answers the portal to a browser and the JSON index to a client that asks for JSON.
func TestPortal_RootIsHTMLForBrowsersAndJSONForClients(t *testing.T) {
	api := portalAPI(t)

	for _, accept := range []string{"", "*/*", "text/html,application/json;q=0.9"} {
		rec := do(api, http.MethodGet, "/", "", "Accept", accept)
		require.Equal(t, http.StatusOK, rec.Code, accept)
		require.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"), accept)
		require.Contains(t, rec.Header().Get("Vary"), "Accept")
		require.Contains(t, rec.Body.String(), `<section class="hero">`)
	}

	rec := do(api, http.MethodGet, "/", "", "Accept", "application/json")
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	var doc struct{ Name string }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &doc))
	require.Equal(t, "EVE-Cyno Data API", doc.Name)
}

// Every offered tool has a page; a tool that is not offered, and any other name, is a 404.
func TestPortal_EveryOfferedToolHasAPage(t *testing.T) {
	api := portalAPI(t)
	offered := 0
	for _, tl := range catalog.Tools() {
		rec := do(api, http.MethodGet, "/docs/tools/"+tl.Name, "")
		if !tl.Tier.Offered() {
			requireError(t, rec, http.StatusNotFound, "not_found")
			continue
		}
		offered++
		require.Equal(t, http.StatusOK, rec.Code, tl.Name)
		body := rec.Body.String()
		require.Contains(t, body, `<h1 class="mono">`+tl.Name+`</h1>`, tl.Name)
		require.Contains(t, body, `data-tier="`+tl.Tier.String()+`"`, tl.Name)
		require.Contains(t, body, tl.Summary, tl.Name)
		require.Contains(t, body, `<div class="tbl params">`, "%s: the parameters table", tl.Name)
		require.Contains(t, body, `class="p-name">`+tl.ParamOrder[0]+`</span>`, tl.Name)
		require.Equal(t, tl.Upstream, strings.Contains(body, `<span class="badge badge-live">`), "%s: the live badge follows Tool.Upstream", tl.Name)
		require.Equal(t, tl.Upstream, strings.Contains(body, "per-caller live limit"), "%s: the live limit is stated on live tools only", tl.Name)
		require.Equal(t, tl.LiveESI(), strings.Contains(body, "<code>upstream_busy</code>: the shared ESI budget"), "%s: the 503 row is for ESI tools only", tl.Name)
		if tl.Data != nil {
			require.Contains(t, body, "Typed result: "+tl.Data.Name(), tl.Name)
		}
		require.Contains(t, body, "/docs/tools"+"#tools-", tl.Name)
	}
	require.Equal(t, 34, offered, "the public service offers 34 tools")

	for _, name := range []string{"no_such_tool", "convert_isk_to_real", "GET_MARKET_PRICE", "get_market_price.json"} {
		requireError(t, do(api, http.MethodGet, "/docs/tools/"+name, ""), http.StatusNotFound, "not_found")
	}
}

// Keyed tools show the request and a note; public tools show the recorded response.
func TestPortal_ExamplesByTier(t *testing.T) {
	// There is no byo-key tier: appraise_items is public with an optional Janice key.
	api := portalAPI(t)
	require.NotContains(t, do(api, http.MethodGet, "/docs/tools", "").Body.String(), "byo-key")
	require.Contains(t, do(api, http.MethodGet, "/docs/tools/appraise_items", "").Body.String(), "Optional: your own Janice API key")
	for _, tl := range catalog.Tools() {
		if !tl.Tier.Offered() {
			continue
		}
		body := do(api, http.MethodGet, "/docs/tools/"+tl.Name, "").Body.String()
		hasResponse := strings.Contains(body, `id="`+tl.Name+`-response"`)
		require.Equal(t, tl.Tier == catalog.TierPublic, hasResponse, tl.Name)
		if tl.Tier != catalog.TierPublic {
			require.Contains(t, body, "No recorded response", tl.Name)
		}
		switch tl.Tier {
		case catalog.TierKeyed:
			require.Contains(t, body, "Authorization: Bearer &lt;your API key&gt;", tl.Name)
		}
		if tl.Upstream && len(tl.UpstreamArgs) == 0 {
			require.Contains(t, body, "live "+tl.UpstreamName+" values change", "%s: a live response is a snapshot", tl.Name)
		}
		require.Contains(t, body, "Node 18+", tl.Name)
	}
}

// The pages carry a CSP without inline script: script-src is 'self' and no page has an
// inline script or event handler attribute.
func TestPortal_CSPAndNoInlineScript(t *testing.T) {
	api := portalAPI(t)
	paths := []string{"/", "/docs/", "/docs/claude-code", "/docs/mcp", "/docs/rest", "/docs/tools", "/docs/access", "/docs/attribution", "/docs/terms", "/docs/tools/get_fits"}
	for _, p := range paths {
		rec := do(api, http.MethodGet, p, "")
		require.Equal(t, http.StatusOK, rec.Code, p)
		csp := rec.Header().Get("Content-Security-Policy")
		require.Contains(t, csp, "script-src 'self';", p)
		require.Contains(t, csp, "default-src 'none'", p)
		require.Contains(t, csp, "frame-ancestors 'none'", p)
		require.NotContains(t, csp, "unsafe-eval", p)
		for _, d := range strings.Split(csp, ";") {
			if strings.HasPrefix(strings.TrimSpace(d), "script-src") {
				require.NotContains(t, d, "unsafe-inline", p)
			}
		}
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), p)
		body := rec.Body.String()
		for _, tag := range scriptTagRE.FindAllString(body, -1) {
			require.True(t, strings.Contains(tag, ` src="/assets/`) || strings.Contains(tag, `type="application/json"`), "%s: inline script %s", p, tag)
		}
		require.False(t, handlerRE.MatchString(body), "%s: no event handler attributes", p)
		require.NotContains(t, body, "data-demo", "%s: design-only parts are not ported", p)
		require.NotContains(t, body, "#page=", p)
		require.NotContains(t, body, "data-docs.html", p)
		require.NotContains(t, body, "data-portal.html", p)
	}
	// the plain terms page has no script at all and one inline stylesheet, allowed by hash
	rec := do(api, http.MethodGet, "/terms", "")
	require.Regexp(t, `default-src 'none'; style-src 'sha256-[A-Za-z0-9+/=]+'`, rec.Header().Get("Content-Security-Policy"))
}

// Static files live under a versioned path with immutable caching, and the design's CSS and
// JavaScript are served verbatim.
func TestPortal_AssetsAreVersionedAndVerbatim(t *testing.T) {
	api := portalAPI(t)
	homePage := do(api, http.MethodGet, "/", "").Body.String()
	docsPage := do(api, http.MethodGet, "/docs/", "").Body.String()
	homeURLs := assetRE.FindAllStringSubmatch(homePage, -1)
	docsURLs := assetRE.FindAllStringSubmatch(docsPage, -1)
	require.GreaterOrEqual(t, len(homeURLs), 7, "favicons, site-base.css, wordmark-motion.css, home.css, wordmark-once.js, three.min.js, home.js")
	require.GreaterOrEqual(t, len(docsURLs), 5, "site-base.css, wordmark-motion.css, docs.css, favicon, wordmark-once.js, site.js")
	seen := map[string]bool{}
	for _, m := range append(slices.Clone(homeURLs), docsURLs...) {
		u := m[1]
		if seen[u] {
			continue
		}
		seen[u] = true
		rec := do(api, http.MethodGet, u, "")
		require.Equal(t, http.StatusOK, rec.Code, u)
		require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"), u)
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), u)
		require.NotEmpty(t, rec.Body.Bytes(), u)
	}
	ver := versionOf(t, homeURLs)
	for _, f := range []string{"site-base.css", "wordmark-motion.css", "home.css", "wordmark-once.js", "three.min.js", "home.js", "docs.css", "site.js"} {
		require.True(t, seen["/assets/"+ver+"/"+f], f)
	}
	// no page links portal.css and tokens.css any more, but they stay served and versioned
	for _, f := range []string{"portal.css", "tokens.css"} {
		rec := do(api, http.MethodGet, "/assets/"+ver+"/"+f, "")
		require.Equal(t, http.StatusOK, rec.Code, f)
		require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"), f)
	}

	// a stale version still finds the file, but is only briefly cacheable
	stale := do(api, http.MethodGet, "/assets/000000000000/portal.css", "")
	require.Equal(t, http.StatusOK, stale.Code)
	require.Equal(t, "public, max-age=300", stale.Header().Get("Cache-Control"))
	requireError(t, do(api, http.MethodGet, "/assets/"+ver+"/nope.css", ""), http.StatusNotFound, "not_found")

	// CSS and JS are the design files, byte for byte. The snapshots in testdata/design are
	// copies of the Claude Design files the portal assets come from; line 1 of each names the
	// design file and its version and sha256 (the design system's id is left out of this public
	// repository). A design sync replaces the snapshots together with the assets, so this check
	// fails until both agree. A missing snapshot fails the test: it never skips.
	for _, asset := range []string{"portal.css", "docs.css", "site.js", "site-base.css", "wordmark-motion.css", "home.css", "wordmark-once.js", "home.js"} {
		want, err := os.ReadFile(filepath.Join("testdata", "design", asset))
		require.NoError(t, err, "design snapshot for %s", asset)
		first, body, _ := strings.Cut(string(want), "\n")
		require.Regexp(t, snapshotSourceRE, first, "line 1 of the %s snapshot names its design file and version", asset)
		require.NotContains(t, first, designToolHost, asset)
		got := do(api, http.MethodGet, "/assets/"+ver+"/"+asset, "").Body.String()
		require.Equal(t, body, got, "%s differs from the design snapshot", asset)
	}
}

// The home page and the docs pages load their own design files; the docs pages share site-base.css
// and wordmark-motion.css with the home, and neither loads tokens.css or portal.css.
func TestPortal_HomeLoadsOnlyItsAssets(t *testing.T) {
	api := portalAPI(t)
	home := do(api, http.MethodGet, "/", "").Body.String()
	for _, f := range []string{"site-base.css", "wordmark-motion.css", "home.css", "three.min.js", "wordmark-once.js", "home.js"} {
		require.Regexp(t, `(?:href|src)="/assets/[0-9a-f]{12}/`+regexp.QuoteMeta(f)+`"`, home, f)
	}
	for _, f := range []string{"tokens.css", "portal.css", "docs.css", "site.js"} {
		require.NotContains(t, home, "/"+f+`"`, "home must not load "+f)
	}
	docs := do(api, http.MethodGet, "/docs/", "").Body.String()
	for _, f := range []string{"site-base.css", "wordmark-motion.css", "docs.css", "wordmark-once.js", "site.js"} {
		require.Regexp(t, `(?:href|src)="/assets/[0-9a-f]{12}/`+regexp.QuoteMeta(f)+`"`, docs, f)
	}
	for _, f := range []string{"tokens.css", "portal.css", "home.css", "three.min.js", "home.js"} {
		require.NotContains(t, docs, "/"+f+`"`, "docs must not load "+f)
	}
}

// threeR128SHA256 is three.min.js r128 exactly as cdnjs serves it. The portal serves it from
// its own origin (the CSP allows scripts from 'self' only).
const threeR128SHA256 = "9274bbcec8d96168626c732b5d31c775aa8cfb7eaa0599bec0c175908a2c1ce2"

func TestPortal_ThreeIsR128(t *testing.T) {
	api := portalAPI(t)
	home := do(api, http.MethodGet, "/", "").Body.String()
	m := regexp.MustCompile(`src="(/assets/[0-9a-f]{12}/three\.min\.js)"`).FindStringSubmatch(home)
	require.NotNil(t, m, "the home page loads three.min.js from its own assets")
	rec := do(api, http.MethodGet, m[1], "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/javascript")
	sum := sha256.Sum256(rec.Body.Bytes())
	require.Equal(t, threeR128SHA256, hex.EncodeToString(sum[:]))

	notice, err := os.ReadFile(filepath.Join("..", "THIRD_PARTY.md"))
	require.NoError(t, err)
	require.Contains(t, string(notice), "three.js", "THIRD_PARTY.md carries the three.js licence line")
	require.Contains(t, string(notice), "r128")
	require.Contains(t, string(notice), "MIT")
}

// designToolHost is the design tool's domain, spelled in two parts so this file never names it.
const designToolHost = "claude" + ".ai"

// The design files carry no proposal chrome and no link to the design tool or a CDN.
func TestPortal_HomeHasNoProposalChrome(t *testing.T) {
	api := portalAPI(t)
	home := do(api, http.MethodGet, "/", "").Body.String()
	for _, bad := range []string{designToolHost, "Design proposal", `aria-label="Proposals"`, `class="proposal"`, "cdnjs"} {
		require.NotContains(t, home, bad)
	}
	for _, f := range []string{"home.css", "home.js", "site-base.css", "wordmark-motion.css", "wordmark-once.js"} {
		body := do(api, http.MethodGet, "/assets/000000000000/"+f, "").Body.String()
		require.NotEmpty(t, body, f)
		for _, bad := range []string{designToolHost, "cdnjs", ".proposal"} {
			require.NotContains(t, body, bad, f)
		}
	}
}

// The home page carries the full Fenris Creations notice, as every public page must.
func TestPortal_HomeCarriesTheFCNotice(t *testing.T) {
	const notice = "© 2014 Fenris Creations hf. All rights reserved. 'EVE', 'EVE Online', 'Fenris Creations', and all related logos and images are trademarks or registered trademarks of Fenris Creations hf. This material is used with limited permission of Fenris Creations. No official affiliation or endorsement by Fenris Creations is stated or implied. Created under the EVE Developer License Agreement."
	home := do(portalAPI(t), http.MethodGet, "/", "").Body.String()
	require.Contains(t, home, notice)
	require.Contains(t, home, `<a href="https://wiki.eveuniversity.org/">EVE University Wiki</a>, licensed <a href="https://creativecommons.org/licenses/by-sa/4.0/">CC BY-SA 4.0</a>`)
}

// snapshotSourceRE is line 1 of a design snapshot: the Claude Design file and its etag, in a
// CSS or JS comment (a file under brand/ names that folder). Since the design moved to an Artifact (2026-10-27) a sync writes the Artifact version
// and the sha256 instead of the etag; older snapshots keep the etag form.
var snapshotSourceRE = regexp.MustCompile(`^(/\*|//) source: (claude-design eve-cyno/project/[a-z-]+\.(css|js) etag [0-9]+|claude-design-artifact version [0-9]+-[0-9a-f]+ project/eve-cyno/project/(brand/)?[a-z-]+\.(css|js) sha256 [0-9a-f]{64})( \*/)?$`)

func versionOf(t *testing.T, urls [][]string) string {
	t.Helper()
	m := regexp.MustCompile(`^/assets/([0-9a-f]{12})/`).FindStringSubmatch(urls[0][1])
	require.NotNil(t, m, urls[0][1])
	return m[1]
}

// The counts, tool lists and limits on the pages come from the catalog and the Surface.
func TestPortal_RendersTheCatalogAndLimits(t *testing.T) {
	lim := dataapi.DefaultLimits()
	lim.MCP = dataapi.Rate{Max: 77, Window: time.Minute}
	lim.UpstreamTool = dataapi.Rate{Max: 9, Window: time.Minute}
	cfg := publicConfig()
	cfg.Limits = &lim
	api := newAPI(t, cfg)

	home := do(api, http.MethodGet, "/", "").Body.String()
	require.Contains(t, home, `<span data-slot="tools_offered">34</span>`)
	require.Contains(t, home, `<span data-slot="tools_public">33</span>`)
	require.Contains(t, home, `<span data-slot="tools_upstream">11</span>`, "every live tool: nine ESI, one EvE-Scout, one zKillboard")
	require.Contains(t, home, `<b><span data-slot="tools_upstream">11</span></b> tools · <span data-slot="limit_upstream">9</span> calls/min per caller, shared`)
	require.Contains(t, home, `<span data-slot="limit_mcp">77</span>`)
	require.Contains(t, home, `ESI, EvE-Scout and zKillboard, <span data-slot="limit_upstream">9</span> calls/min shared`)
	require.Contains(t, home, `<span data-slot="tools_public_label">33 tools</span>`)
	require.Contains(t, home, `<span data-slot="tools_keyed_label">1 tool</span>`)
	require.Contains(t, home, `<span data-slot="lobe_total">6</span>`, "the lobes of the atlas")
	for _, tl := range catalog.Tools() {
		link := `<a href="/docs/tools/` + tl.Name + `">` + tl.Name + `</a>`
		require.Equal(t, tl.Tier.Offered(), strings.Contains(home, link), "%s: the atlas lists exactly the offered tools", tl.Name)
	}
	require.Equal(t, 34, strings.Count(home, "<li data-tool"), "one atlas row per offered tool")
	require.NotContains(t, home, "community_fits", "the community-fit count is not known to the service: the slot is hidden")
	require.NotContains(t, home, "~8,150")

	index := do(api, http.MethodGet, "/docs/tools", "").Body.String()
	for _, tl := range catalog.Tools() {
		link := `href="/docs/tools/` + tl.Name + `"`
		if tl.Tier.Offered() {
			require.Contains(t, index, link, tl.Name)
			require.Contains(t, index, `data-tool="`+tl.Name+`" data-tier="`+tl.Tier.String()+`"`, tl.Name)
		} else {
			require.NotContains(t, index, link, tl.Name)
		}
	}
	require.Contains(t, index, `data-filter="live">Live <span class="n">11</span>`, "every live tool: nine ESI, one EvE-Scout, one zKillboard")

	access := do(api, http.MethodGet, "/docs/access", "").Body.String()
	require.Contains(t, access, "77 per minute")
	require.Contains(t, access, "9 per minute")
	attribution := do(api, http.MethodGet, "/docs/attribution", "").Body.String()
	require.Contains(t, attribution, "Fenris Creations hf. All rights reserved")
	require.Contains(t, attribution, "https://www.fuzzwork.co.uk/dump/")
	terms := do(api, http.MethodGet, "/docs/terms", "").Body.String()
	require.Contains(t, terms, `/terms`)
	require.Contains(t, terms, "2026-11-20", "the date comes from terms.md")
}

// The live copy follows the kind of live data a tool reads: every call live ESI, every call
// live EvE-Scout (one shared limit, never upstream_busy), or live ESI only with its options.
func TestPortal_LiveCopyByKind(t *testing.T) {
	api := portalAPI(t)
	// page is the article of a tool page: the nav and the search index on every page name the
	// other tools' live badges too.
	page := func(name string) string {
		rec := do(api, http.MethodGet, "/docs/tools/"+name, "")
		require.Equal(t, http.StatusOK, rec.Code, name)
		body := rec.Body.String()
		start, end := strings.Index(body, `<article class="doc"`), strings.Index(body, "</article>")
		require.True(t, start >= 0 && end > start, name)
		return body[start:end]
	}
	const limit = "the per-caller live limit that all live tools share: 5 calls per minute without a key, 10 with one (REST and MCP together)"
	const row429 = "<code>rate_limited</code>: over the route limit or the per-caller live limit (5 calls/min without a key, 10 with one, shared by all live tools)."

	esi := page("get_market_price")
	require.Contains(t, esi, `<span class="badge badge-live">live ESI</span>`)
	require.Contains(t, esi, `<p class="callout-title">Live ESI data</p><p>Reads live public data from EVE's ESI`)
	require.Contains(t, esi, "Every call counts against "+limit)
	require.Contains(t, esi, "plus <b>5 calls/min</b> on the per-caller live limit, shared by all live tools (10 with a key; REST and MCP together)")
	require.Contains(t, esi, row429)
	require.Contains(t, esi, "<code>upstream_busy</code>: the shared ESI budget is nearly spent.")

	scout := page("get_thera_connections")
	require.Contains(t, scout, `<span class="badge badge-live">live EvE-Scout</span>`)
	require.Contains(t, scout, `<p class="callout-title">Live EvE-Scout data</p><p>Reads live Thera and Turnur connections from EvE-Scout (Signal Cartel)`)
	require.Contains(t, scout, "Every call counts against "+limit)
	require.Contains(t, scout, "It never answers <code>upstream_busy</code>: when EvE-Scout does not answer, it serves its last copy if that is at most an hour old, with the copy's time in <code>as_of</code>; otherwise <code>result.text</code> says the connections are unavailable.")
	require.Contains(t, scout, "; live EvE-Scout values change.</p>", "the example caption says the connections change")
	require.Contains(t, scout, `/llms-full.txt#get_thera_connections"><svg class="ico" aria-hidden="true"><use href="#i-ext"/></svg>In llms-full.txt</a>`)
	require.Contains(t, scout, row429)
	require.NotContains(t, scout, "live ESI")
	require.NotContains(t, scout, "Live ESI")
	require.NotContains(t, scout, "<code>upstream_busy</code>: the shared ESI budget")

	optional := page("plan_jump_route")
	require.Contains(t, optional, `<span class="badge badge-live">live with options</span>`)
	require.Contains(t, optional, `<p class="callout-title">SDE-only by default</p><p>Answers from the SDE unless a call sets <code>avoid_incursions</code> or <code>live_info</code>: those read live public data from EVE's ESI`)
	require.Contains(t, optional, "Only such calls count against "+limit)
	require.Contains(t, optional, "plus <b>5 calls/min</b> on the per-caller live limit for calls with <code>avoid_incursions</code> or <code>live_info</code>, shared by all live tools (10 with a key; REST and MCP together)")
	require.Contains(t, optional, "<code>upstream_busy</code>: the shared ESI budget is nearly spent.")
	require.NotContains(t, optional, "Live ESI data")
	require.NotContains(t, optional, "live ESI values change", "the example sets no live option: the answer is from the SDE")

	chain := page("get_production_chain")
	require.Contains(t, chain, `<span class="badge badge-live">live with options</span>`)
	require.Contains(t, chain, `<p class="callout-title">SDE-only by default</p><p>Answers from the SDE unless a call sets <code>system</code>: those read live public data from EVE's ESI`)
	require.Contains(t, chain, "Only such calls count against "+limit)
	require.NotContains(t, chain, "live ESI values change", "the example sets no system: the answer is from the SDE")

	plain := page("compute_fit_stats")
	require.NotContains(t, plain, "badge-live")
	require.NotContains(t, plain, "live limit")

	index := do(api, http.MethodGet, "/docs/tools", "").Body.String()
	require.Contains(t, index, `data-tool="get_market_price" data-tier="public" data-upstream="true"`)
	require.Contains(t, index, `data-tool="get_thera_connections" data-tier="public" data-upstream="true"`)
	require.Contains(t, index, `data-tool="plan_jump_route" data-tier="public" data-upstream="true"`)
	require.Contains(t, index, `<span class="badge badge-live">live EvE-Scout</span>`)
	require.Contains(t, index, `<span class="badge badge-live">live with options</span>`)
	require.Contains(t, index, `>get_thera_connections<span class="dot" title="live EvE-Scout"></span></a>`, "the nav dot names the upstream")
	require.Contains(t, index, `>plan_jump_route<span class="dot" title="live with options"></span></a>`)
	require.NotContains(t, index, "Live ESI")

	access := do(api, http.MethodGet, "/docs/access", "").Body.String()
	for _, want := range []string{
		`<li><a href="#access-esi">Live tools</a></li>`,
		`<h2 id="access-esi">Live tools<a`,
		"<td>Live tools, REST and MCP together</td>",
		"They share one fair-use limit of 5 calls per minute per caller without a key and 10 with one (REST and MCP together, counted across every live tool)",
		"<code>get_market_price</code>, <code>get_type_info</code>, ",
		" read live public data from EVE's ESI",
		"<li><code>plan_jump_route</code> answers from the SDE and reads live ESI only when a call sets <code>avoid_incursions</code> or <code>live_info</code>; only those calls count against the limit.</li>",
		"<li><code>get_production_chain</code> answers from the SDE and reads live ESI only when a call sets <code>system</code>; only those calls count against the limit.</li>",
		"<li><code>get_blueprint_research</code> answers from the SDE and reads live ESI only when a call sets <code>system</code>; only those calls count against the limit.</li>",
		"<li><code>get_thera_connections</code> reads live Thera and Turnur connections from EvE-Scout (Signal Cartel)",
		"the ESI tools are refused with <code>503 upstream_busy</code> and <code>Retry-After</code> (<code>get_production_chain</code>, <code>get_blueprint_research</code> and <code>plan_jump_route</code> only on calls with their live options); <code>get_thera_connections</code> never answers it.",
		"<dt>Live tools</dt><dd>5 calls per minute per caller without a key, 10 with one, counted across every live tool",
	} {
		require.Contains(t, access, want)
	}
	require.NotContains(t, access, "Live ESI tools")
	require.NotContains(t, access, "<code>get_thera_connections</code>, ", "the EvE-Scout tool is not in the ESI list")

	// The landing page counts and labels the same live tools, and credits EvE-Scout.
	home := do(api, http.MethodGet, "/", "").Body.String()
	for _, want := range []string{
		`<div class="k">Live tools</div><div class="n"><span data-slot="tools_upstream">11</span>`,
		`<h3>Live ESI, EvE-Scout and zKillboard</h3><p>Market prices and history, type info, sovereignty, system activity and jump-route checks from ESI, through a shared cache that follows ESI's <code>Expires</code>; Thera and Turnur connections from EvE-Scout (Signal Cartel); the newest kills in a system from zKillboard.</p>`,
		`<li data-tool><div class="th"><a href="/docs/tools/get_market_price">get_market_price</a><span class="chip live">live ESI</span></div>`,
		`<li data-tool><div class="th"><a href="/docs/tools/get_thera_connections">get_thera_connections</a><span class="chip live">live EvE-Scout</span></div>`,
		`<li data-tool><div class="th"><a href="/docs/tools/plan_jump_route">plan_jump_route</a><span class="chip live">live with options</span></div>`,
		`<li data-tool><div class="th"><a href="/docs/tools/get_recent_kills">get_recent_kills</a><span class="chip live">live zKillboard</span></div>`,
		`<li data-tool class="key"><div class="th"><a href="/docs/tools/analyze_battle">analyze_battle</a><span class="chip keyed">API key</span></div>`,
		`<h3>EvE-Scout / Signal Cartel</h3>`,
		"One shared cached copy: at most one request per cache lifetime, or one a minute while EvE-Scout does not answer.",
		"live ESI, EvE-Scout and zKillboard reads and community fits",
	} {
		require.Contains(t, home, want)
	}
	require.NotContains(t, home, "never more than one request per cache lifetime", "an outage retries once a minute")
	for _, gone := range []string{"Live ESI tools", "live ESI tools", "live ESI reads", "<h3>Live ESI</h3>"} {
		require.NotContains(t, home, gone)
	}
	attribution := do(api, http.MethodGet, "/docs/attribution", "").Body.String()
	require.Contains(t, attribution, "the fit sites, EvE-Scout, Janice, Pyfa")
	require.Contains(t, attribution, `<a href="https://www.eve-scout.com/">EvE-Scout / Signal Cartel</a>`)
}

// Without API keys the pages say so; with keys they do not.
func TestPortal_KeysNote(t *testing.T) {
	withKeys := do(portalAPI(t), http.MethodGet, "/docs/access", "").Body.String()
	require.NotContains(t, withKeys, "no keys are issued")
	// The start tip spells out a count of one, as the design does.
	start := do(portalAPI(t), http.MethodGet, "/docs/", "").Body.String()
	require.Contains(t, start, " tools are public;</b> one needs ")
	require.NotContains(t, start, "</b> 1 need")

	cfg := publicConfig()
	cfg.Auth = nil
	without := do(newAPI(t, cfg), http.MethodGet, "/docs/access", "").Body.String()
	require.Contains(t, without, "no keys are issued on this service yet")
	startWithout := do(newAPI(t, cfg), http.MethodGet, "/docs/", "").Body.String()
	require.Contains(t, startWithout, " tools are public;</b> one needs an API key, and no keys are issued yet.")
}

// With keys on, the pages explain how to get a key and state the limits and the daily cap
// from the configuration, never from literals; without keys none of it appears.
func TestPortal_KeysCopyFollowsConfig(t *testing.T) {
	get := func(cfg dataapi.Config, path string) string {
		return do(newAPI(t, cfg), http.MethodGet, path, "").Body.String()
	}
	def := get(publicConfig(), "/docs/access")
	require.Contains(t, def, `The per-minute route limits in the "With a key" column above, and a daily cap of 10,000 requests per key (UTC day, resets at 00:00 UTC).`)
	require.Contains(t, def, "daily trial limit of 2,000 requests per client", "the trial cap is stated")
	cfg := publicConfig()
	cfg.KeyedLimitFactor, cfg.KeyDailyCap = 3, 1234567
	access := get(cfg, "/docs/access")
	require.Contains(t, access, "/apikey create")
	require.Contains(t, access, "180 per minute", "a route without an explicit keyed figure gets the factor (60 x 3)")
	require.Contains(t, access, "daily cap of 1,234,567 requests per key")
	require.Contains(t, access, "429 daily_quota_exceeded")
	require.Contains(t, get(cfg, "/docs/mcp"), "and 1,234,567 a day with an API key")
	require.Contains(t, get(cfg, "/"), "Over the daily cap: <code>429 daily_quota_exceeded</code>")
	require.Contains(t, get(cfg, "/"), `<span data-slot="limit_key_day">1,234,567</span>`, "the caps are in the limits table")
	require.Contains(t, get(cfg, "/"), "No cookies, no analytics. An account only if you create an API key.")

	cfg.KeyDailyCap = 0
	require.Contains(t, get(cfg, "/docs/rest"), "daily_quota_exceeded", "the trial cap of a client without a key is still stated")
	cfg.AnonDailyCap = 0
	require.NotContains(t, get(cfg, "/"), "Over the daily cap")
	require.NotContains(t, get(cfg, "/docs/access"), "daily_quota_exceeded")
	require.NotContains(t, get(cfg, "/docs/rest"), "daily_quota_exceeded")

	cfg = publicConfig()
	cfg.Auth = nil
	require.NotContains(t, get(cfg, "/"), "Over the daily cap")
	require.NotContains(t, get(cfg, "/docs/access"), "/apikey create")
	require.Contains(t, get(cfg, "/docs/access"), "per key. No keys are issued yet")
	require.Contains(t, get(cfg, "/docs/mcp"), "calls per minute per caller, shared with REST")
	require.Contains(t, get(publicConfig(), "/docs/mcp"), "calls per minute per caller without a key and 10 with one, shared with REST")
	require.Contains(t, get(cfg, "/"), "No cookies, no accounts, no analytics.")
}

// The home example is plain code that copies as shown (no prompt markers, no token spans), with
// the tool name and "attribution" in bold and the design's two-space curl continuation lines;
// the docs pages keep their highlighting.
func TestPortal_HomeExampleIsPlain(t *testing.T) {
	api := portalAPI(t)
	home := do(api, http.MethodGet, "/", "").Body.String()
	require.NotContains(t, home, "data-nocopy")
	require.NotContains(t, home, "tk-")
	require.Contains(t, home, "/tool/<b>get_market_price</b>")
	require.Contains(t, home, `<b>"attribution"</b>`)
	require.Contains(t, home, "\\\n  -H 'Content-Type: application/json' \\\n  -d '")
	require.NotContains(t, home, "\n    -H")
	require.Contains(t, do(api, http.MethodGet, "/docs/", "").Body.String(), "tk-p")
}

// The search box reads a JSON index: every page and every offered tool, inline and at
// /docs/search.json.
func TestPortal_SearchIndex(t *testing.T) {
	api := portalAPI(t)
	rec := do(api, http.MethodGet, "/docs/search.json", "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	var idx []struct {
		T, U, K, Tier, S, Live string
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &idx))

	urls := map[string]bool{}
	live := map[string]string{}
	for _, e := range idx {
		urls[e.U] = true
		require.NotEmpty(t, e.T)
		require.NotEmpty(t, e.S)
		if e.Live != "" {
			live[e.T] = e.Live
		}
	}
	// The live field is the badge the search popup prints, one per live kind.
	require.Equal(t, "live ESI", live["get_market_price"])
	require.Equal(t, "live EvE-Scout", live["get_thera_connections"])
	require.Equal(t, "live with options", live["plan_jump_route"])
	require.NotContains(t, live, "compute_fit_stats")
	n := 0
	for _, tl := range catalog.Tools() {
		if tl.Tier.Offered() && tl.Upstream {
			n++
		}
	}
	require.Len(t, live, n, "every offered live tool, and only those, carries a live badge")
	for _, u := range []string{"/docs/", "/docs/claude-code", "/docs/mcp", "/docs/rest", "/docs/tools", "/docs/access", "/docs/attribution", "/docs/terms", "/#credits"} {
		require.True(t, urls[u], u)
	}
	for _, tl := range catalog.Tools() {
		require.Equal(t, tl.Tier.Offered(), urls["/docs/tools/"+tl.Name], tl.Name)
	}

	page := do(api, http.MethodGet, "/docs/rest", "").Body.String()
	m := regexp.MustCompile(`(?s)<script type="application/json" data-search-index>\s*(.*?)\s*</script>`).FindStringSubmatch(page)
	require.NotNil(t, m)
	require.JSONEq(t, rec.Body.String(), m[1], "the inline index is the served one")
}

func TestPortal_DocsRedirectAndMethods(t *testing.T) {
	api := portalAPI(t)
	rec := do(api, http.MethodGet, "/docs", "")
	require.Equal(t, http.StatusMovedPermanently, rec.Code)
	require.Equal(t, "/docs/", rec.Header().Get("Location"))
	requireError(t, do(api, http.MethodPost, "/docs/mcp", ""), http.StatusMethodNotAllowed, "method_not_allowed")
	requireError(t, do(api, http.MethodGet, "/docs/nope", ""), http.StatusNotFound, "not_found")
}

// The portal exists only where the docs routes do.
func TestPortal_OnlyWithDocs(t *testing.T) {
	api := newAPI(t, dataapi.Config{})
	for _, p := range []string{"/docs/", "/docs/tools/get_market_price", "/docs/search.json", "/assets/abc/portal.css"} {
		require.Equal(t, http.StatusNotFound, do(api, http.MethodGet, p, "").Code, p)
	}
}

// Docs pages count against the docs limiter; assets do not.
func TestPortal_LimiterCoversPagesNotAssets(t *testing.T) {
	lim := dataapi.DefaultLimits()
	lim.Docs = dataapi.Rate{Max: 2, Window: time.Minute}
	cfg := publicConfig()
	cfg.Limits = &lim
	api := newAPI(t, cfg)
	for i := 0; i < 2; i++ {
		require.Equal(t, http.StatusOK, doFrom(api, "192.0.2.1:1", http.MethodGet, "/docs/mcp", "").Code)
	}
	requireError(t, doFrom(api, "192.0.2.1:1", http.MethodGet, "/docs/mcp", ""), http.StatusTooManyRequests, "rate_limited")
	for i := 0; i < 5; i++ {
		require.Equal(t, http.StatusOK, doFrom(api, "192.0.2.1:1", http.MethodGet, "/assets/x/portal.css", "").Code)
	}
}

// The terms say what an API key and an account-page session store, that an account is needed only for a key, made
// on the account page or in Discord, that only the account page sets cookies, and how an account is deleted.
func TestTerms_DescribeKeyData(t *testing.T) {
	md := do(portalAPI(t), http.MethodGet, "/terms.md", "").Body.String()
	require.Contains(t, md, "Last updated: 2026-11-20")
	require.Contains(t, md, "The data API runs no analytics and sets cookies only on its account page, data.eve-cyno.dev/account")
	require.Contains(t, md, "An account is needed only to create an API key: sign in with EVE Online on data.eve-cyno.dev/account, or run /apikey in our Discord server.")
	require.Contains(t, md, "with the EVE character id, its owner hash and the character name, a hash of the session cookie (never the cookie itself)")
	require.Contains(t, md, "You can delete your account with Delete the account on data.eve-cyno.dev/account")
	require.Contains(t, md, "an account with a Discord login is deleted only in Settings on ai.eve-cyno.dev")
	require.Contains(t, md, "On ai.eve-cyno.dev, anonymous visitors are not signed in and get no cookie.")
	require.NotContains(t, md, "sets no cookies")
	require.NotContains(t, md, "or Discord on ai.eve-cyno.dev")
	require.Contains(t, md, "a hash of the key (never the key)")
	require.NotContains(t, md, "no accounts")
	require.NotContains(t, md, "(or your API key id) is held in memory")
}

// The terms name the game company Fenris Creations; CCP appears only as its former name.
func TestTerms_NameFenrisCreations(t *testing.T) {
	md := do(portalAPI(t), http.MethodGet, "/terms.md", "").Body.String()
	require.Contains(t, md, "belong to Fenris Creations hf. (formerly CCP Games).")
	require.Equal(t, 1, strings.Count(md, "CCP"), "CCP only as the former name")
}

// The hosted "how to get a key" copy (Discord /apikey, 3 keys) is shown only when the self-serve
// key store is wired; a key-file-only service says the operator issues keys. The account page is
// offered only while the EVE sign-in is on: with it off (the rollback without a redeploy) the pages
// send key seekers to Discord alone, never to a /account that answers 404. Keys are no longer made
// in the chat's settings, and no page says they will move.
func TestPortal_HostedKeyCopyNeedsSelfServe(t *testing.T) {
	pages := []string{"/", "/docs/access", "/docs/tools", "/docs/mcp", "/docs/rest", "/docs/terms"}
	hosted := []string{"/apikey create", "3 active keys", "An account only if you create"}
	account := []string{"sign in with EVE Online on data.eve-cyno.dev/account", `href="/account"`, "data.eve-cyno.dev/account or Discord"}
	body := func(api http.Handler) string {
		var all strings.Builder
		for _, p := range pages {
			rec := do(api, http.MethodGet, p, "")
			require.Equal(t, http.StatusOK, rec.Code, p)
			all.WriteString(rec.Body.String())
		}
		return all.String()
	}
	selfServe := func(on bool) http.Handler {
		cfg := publicConfig()
		cfg.PublicURL = "https://data.example.test"
		cfg.SelfServe = on
		return newAPI(t, cfg)
	}
	signIn := newAcctFix(t, func(c *dataapi.Config) { c.Docs = true })
	require.Equal(t, http.StatusOK, do(signIn.api, http.MethodGet, "/account", "").Code)
	withSignIn, withoutSignIn, without := body(signIn.api), body(selfServe(true)), body(selfServe(false))
	require.Equal(t, http.StatusNotFound, do(selfServe(true), http.MethodGet, "/account", "").Code)

	for _, h := range hosted {
		require.Contains(t, withSignIn, h)
		require.Contains(t, withoutSignIn, h)
		require.NotContains(t, without, h)
	}
	for _, a := range account {
		require.Contains(t, withSignIn, a)
		require.NotContains(t, withoutSignIn, a, "no account page while the sign-in is off")
		require.NotContains(t, without, a)
	}
	require.NotContains(t, withoutSignIn, "account page")
	require.Contains(t, withoutSignIn, "(free: from Discord, see")
	require.Contains(t, withoutSignIn, "<dd>Run <code>/apikey create</code> in our")
	require.Contains(t, withoutSignIn, "<dd>Run <code>/apikey revoke</code> in Discord")
	require.Contains(t, withoutSignIn, "A free key (/apikey in Discord) connects it")
	for _, stale := range []string{"Settings → Data API keys", "Free keys move", "from Discord or ai.eve-cyno.dev", "Discord or ai.eve-cyno.dev sign-in"} {
		require.NotContains(t, withSignIn, stale)
		require.NotContains(t, withoutSignIn, stale)
	}
	require.Contains(t, without, "issued by the operator of this service")
	require.Contains(t, without, "Keyed callers are rate limited per key.")
}

// The Claude Code and MCP pages carry the shell install path, the user scope, the API key
// header and the check command; every sentence about an API key follows the configuration.
func TestPortal_ClaudeCodeAndMCPPagesCoverKeysScopeAndChecks(t *testing.T) {
	get := func(cfg dataapi.Config, path string) string {
		rec := do(newAPI(t, cfg), http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, path)
		return rec.Body.String()
	}
	lim := dataapi.DefaultLimits()
	lim.MCP = dataapi.Rate{Max: 70, Window: time.Minute}
	cfg := publicConfig()
	cfg.Limits = &lim
	cc, mcp := get(cfg, "/docs/claude-code"), get(cfg, "/docs/mcp")

	require.Contains(t, cc, `<p class="callout-title">From a shell</p>`)
	require.Contains(t, cc, "<code>claude plugin marketplace add eve-cyno/claude-plugins</code>, then <code>claude plugin install eve-cyno@eve-cyno</code>")
	require.Contains(t, cc, "Pass keys with <code>--config api_key=…</code> or <code>--config janice_api_key=…</code>")
	require.Contains(t, cc, "Optional: your keys")
	require.Contains(t, cc, "which turns <code>appraise_items</code> from an ESI estimate into a Janice appraisal")
	require.Contains(t, cc, "an <b>EVE-Cyno API key</b> for daily use and the keyed tool.")
	require.Contains(t, cc, "claude mcp add --transport http --scope user eve-cyno ")
	require.Contains(t, cc, `. With an API key, add <code>--header "X-API-Key: ecd_…"</code>.`)
	require.Contains(t, cc, "Set your key in the plugin (<code>api_key</code>) and it appears.")
	require.Contains(t, cc, "<code>mcp__plugin_eve-cyno_eve-cyno__*</code>")
	require.Contains(t, cc, "<code>/eve-cyno:eve-fit</code>")
	require.Contains(t, cc, "140 MCP requests per minute, 10,000 a day", "the keyed limit is the configured factor times the MCP limit")
	require.Contains(t, cc, "Limits are per caller (per API key when one is sent, otherwise per client IP)")
	require.NotContains(t, cc, "No EVE-Cyno account and no API key")

	require.Contains(t, mcp, "claude mcp add --transport http --scope user eve-cyno ")
	require.Contains(t, mcp, `With Claude Code: add <code>--header "X-API-Key: ecd_…"</code> to the <code>claude mcp add</code> command.`)
	require.Contains(t, mcp, `<span class="tk-k">"X-API-Key"</span>: <span class="tk-s">"&lt;your EVE-Cyno API key, optional&gt;"</span>`)
	require.Contains(t, mcp, "In Claude Code, check it with <code>claude mcp list</code>")
	require.Contains(t, mcp, "<code>claude mcp remove eve-cyno --scope user</code>")
	require.Contains(t, mcp, "<code>mcp__eve-cyno__*</code>")

	// A service that issues no keys renders none of the key sentences.
	cfg.Auth = nil
	cc, mcp = get(cfg, "/docs/claude-code"), get(cfg, "/docs/mcp")
	for _, key := range []string{"--config api_key", "api_key</code>", `X-API-Key: ecd_…`, "EVE-Cyno API key", "Set your key", "with a key", "per API key", "Optional: your keys", "No EVE-Cyno account and no API key"} {
		require.NotContains(t, cc, key, "claude-code page")
		require.NotContains(t, mcp, key, "mcp page")
	}
	require.Contains(t, cc, "Optional: your Janice key")
	require.Contains(t, cc, "Pass the Janice key with <code>--config janice_api_key=…</code>")
	require.Contains(t, cc, "No account is needed. Requests are limited per client IP")
	require.Contains(t, cc, "claude mcp add --transport http --scope user eve-cyno ")
	require.Contains(t, mcp, `<span class="tk-k">"X-Janice-Key"</span>: <span class="tk-s">"&lt;your Janice key, optional&gt;"</span>
      }`)
	require.Contains(t, mcp, "In Claude Code, check it with <code>claude mcp list</code>")
}

// The trial-access copy: a keyed service states the trial number and the key number side by
// side, lists get_fits and list_fits as public and analyze_battle as keyed, and counts the
// daily trial in the privacy lines.
func TestPortal_TrialAccessCopyOnAKeyedService(t *testing.T) {
	api := portalAPI(t)
	home := do(api, http.MethodGet, "/", "").Body.String()
	for _, want := range []string{
		`Try it without a key or an account (trial limits, <span data-slot="limit_anon_day">2,000</span> requests a day)`,
		`requests/min per caller (<span data-slot="limit_mcp_key">120</span> with a key)`,
		`ESI, EvE-Scout and zKillboard, <span data-slot="limit_upstream">5</span> calls/min shared (<span data-slot="limit_upstream_key">10</span> with a key)`,
		`community fits and <span data-slot="tools_upstream">11</span> live tools (ESI, EvE-Scout and zKillboard)`,
		`<thead><tr><th>Limit</th><th>No key</th><th>Free key</th></tr></thead>`,
		`<tr><td>MCP<small>POST /v1/mcp</small></td><td><span data-slot="limit_mcp">60</span>/min</td><td><span data-slot="limit_mcp_key">120</span>/min</td></tr>`,
		`<tr><td>REST tool calls<small>POST /v1/tool/{name}</small></td><td><span data-slot="limit_rest">60</span>/min</td><td><span data-slot="limit_rest_key">120</span>/min</td></tr>`,
		`<tr><td>Live tools<small>REST &#43; MCP</small></td><td><span data-slot="limit_upstream">5</span>/min</td><td><span data-slot="limit_upstream_key">10</span>/min</td></tr>`,
		`<tr><td>Fit search<small>GET /v1/fits/search</small></td><td><span data-slot="limit_fits">30</span>/min</td><td><span data-slot="limit_fits_key">240</span>/min</td></tr>`,
		`<tr><td>Item search<small>GET /v1/items/search</small></td><td><span data-slot="limit_items">120</span>/min</td><td><span data-slot="limit_items_key">240</span>/min</td></tr>`,
		`<tr><td>Requests per day<small>UTC day; docs pages do not count</small></td><td><span data-slot="limit_anon_day">2,000</span></td><td><span data-slot="limit_key_day">10,000</span></td></tr>`,
		"Over the daily cap: <code>429 daily_quota_exceeded</code>",
		`<span data-slot="limit_anon_day">2,000</span>`,
		`<span data-slot="limit_key_day">10,000</span>`,
		"including the daily trial count",
		"Free-text fit search (<code>q</code> on <code>/v1/fits/search</code>) needs a key too",
	} {
		require.Contains(t, home, want)
	}
	require.Equal(t, 6, strings.Count(home, "<tr><td>"), "five per-minute budgets and the daily one")

	tools := do(api, http.MethodGet, "/docs/tools", "").Body.String()
	require.Contains(t, tools, `data-tool="get_fits" data-tier="public"`)
	require.Contains(t, tools, `data-tool="list_fits" data-tier="public"`)
	require.Contains(t, tools, `data-tool="analyze_battle" data-tier="keyed"`)
	require.Contains(t, tools, "Anyone, anonymous included (trial limits).")

	access := do(api, http.MethodGet, "/docs/access", "").Body.String()
	require.Contains(t, access, `<th scope="col" class="num">Without a key (trial)</th><th scope="col" class="num">With a key</th>`)
	for _, pair := range [][2]string{{"60", "120"}, {"60", "120"}, {"30", "240"}, {"5", "10"}} {
		require.Contains(t, access, `<td class="num">`+pair[0]+` per minute</td><td class="num">`+pair[1]+` per minute</td>`)
	}
	require.Contains(t, access, `<td>Per day</td><td class="num">2,000 requests per client (UTC day; docs pages do not count)</td><td class="num">10,000 per key</td>`)
	require.Contains(t, access, "The keyed tool <code>analyze_battle</code>, free-text fit search")

	rest := do(api, http.MethodGet, "/docs/rest", "").Body.String()
	require.Contains(t, rest, `<td class="num">60 / 120</td>`)
	require.Contains(t, rest, `<td class="num">30 / 240</td>`)

	terms := do(api, http.MethodGet, "/docs/terms", "").Body.String()
	require.Contains(t, terms, "Your IP is held in memory for the limits only, including the daily trial count;")
}

// A service without keys shows one set of numbers: no key wording, no trial, no daily item.
func TestPortal_KeylessServiceHasNoTrialCopy(t *testing.T) {
	cfg := publicConfig()
	cfg.Auth = nil
	api := newAPI(t, cfg)
	for _, p := range []string{"/", "/docs/start", "/docs/claude-code", "/docs/mcp", "/docs/rest", "/docs/tools", "/docs/tools/get_market_price", "/docs/access", "/docs/terms"} {
		body := do(api, http.MethodGet, p, "").Body.String()
		for _, bad := range []string{"with a key", "trial", "a day", "/day", "for daily use", "Try it without"} {
			require.NotContains(t, body, bad, p)
		}
	}
	require.Equal(t, 5, strings.Count(do(api, http.MethodGet, "/", "").Body.String(), "<tr><td>"), "five per-minute budgets, no daily one")
}

// The MCP page covers every client, the two install links survive html/template (their schemes
// are not http), the agent skill has an anchor and a TOC entry, and a service without API keys
// says nothing about keys.
func TestPortal_MCPPageCoversEveryClientAndTheSkill(t *testing.T) {
	const (
		cursorHref = `cursor://anysphere.cursor-deeplink/mcp/install?name=eve-cyno&amp;config=eyJ1cmwiOiJodHRwczovL2RhdGEuZXhhbXBsZS50ZXN0L3YxL21jcCJ9`
		vscodeHref = `vscode:mcp/install?%7B%22name%22%3A%22eve-cyno%22%2C%22type%22%3A%22http%22%2C%22url%22%3A%22https%3A%2F%2Fdata.example.test%2Fv1%2Fmcp%22%7D`
	)
	page := func(cfg dataapi.Config, origin, path string) string {
		cfg.PublicURL = origin
		rec := do(newAPI(t, cfg), http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, path)
		return rec.Body.String()
	}
	mcp := page(publicConfig(), "https://data.example.test", "/docs/mcp")
	for _, want := range []string{
		"claude mcp add --transport http --scope user eve-cyno https://data.example.test/v1/mcp",
		"codex mcp add eve-cyno --url https://data.example.test/v1/mcp",
		"gemini mcp add -s user -t http eve-cyno https://data.example.test/v1/mcp",
		`data-tab="desktop">Claude.ai</button>`, `data-tab="cursor">Cursor</button>`, `data-tab="vscode">VS Code</button>`,
		`data-tab="codex">Codex</button>`, `data-tab="gemini">Gemini</button>`, `data-tab="json">JSON</button>`,
		`data-panel="cursor"`, `data-panel="vscode"`, `data-panel="desktop"`,
		`<li><a href="#mcp-skill">Agent skill</a></li>`, `<h2 id="mcp-skill">`,
		"https://raw.githubusercontent.com/eve-cyno/claude-plugins/main/plugins/eve-cyno/skills/eve-data/SKILL.md",
		`href="` + cursorHref + `"`, `href="` + vscodeHref + `"`,
		"Connector calls reach the server from Anthropic's published outbound IPv4 ranges, 160.79.104.0/21 and 153.61.208.0/20 (no outbound IPv6; source: https://platform.claude.com/docs/en/api/ip-addresses). When the server is at capacity it answers HTTP 503 with Retry-After: 1 (code busy), before any authentication error and never charged against a limit; retry after that many seconds. Without a key they share one limit per client",
	} {
		require.Contains(t, mcp, want)
	}
	require.NotContains(t, mcp, "#ZgotmplZ")

	prod := page(publicConfig(), "https://data.eve-cyno.dev", "/docs/mcp")
	require.Contains(t, prod, `href="cursor://anysphere.cursor-deeplink/mcp/install?name=eve-cyno&amp;config=eyJ1cmwiOiJodHRwczovL2RhdGEuZXZlLWN5bm8uZGV2L3YxL21jcCJ9"`)
	require.Contains(t, prod, `href="vscode:mcp/install?%7B%22name%22%3A%22eve-cyno%22%2C%22type%22%3A%22http%22%2C%22url%22%3A%22https%3A%2F%2Fdata.eve-cyno.dev%2Fv1%2Fmcp%22%7D"`)

	keyless := page(dataapi.Config{ToolAPI: dataapi.ToolAPIPublic, Docs: true, MCP: http.NotFoundHandler()}, "https://data.example.test", "/docs/mcp")
	require.Contains(t, keyless, `href="`+cursorHref+`"`)
	require.Contains(t, keyless, "Connector calls reach the server from Anthropic's published outbound IPv4 ranges")
	require.NotContains(t, keyless, "#ZgotmplZ")
	for _, key := range []string{"X-API-Key", "x-api-key", "eve-cyno-key", "bearer-token-env-var", "Without a key they share", "free key"} {
		require.NotContains(t, keyless, key)
	}

	rest := page(publicConfig(), "https://data.example.test", "/docs/rest")
	require.Contains(t, rest, `<a href="/docs/mcp#mcp-skill">eve-data skill</a>`)
}

// TestPortal_LockupAndFaviconsFollowTheCynoWordmark guards the 2026-11-12 CYNO wordmark sync: the data
// wordmark is the inline CYNO svg with the label "EVE-Cyno Data" on every page (the docs top bar plays the
// ignition once, the drawer head and the footer do not), and the head links the 16 px favicon.
func TestPortal_LockupAndFaviconsFollowTheCynoWordmark(t *testing.T) {
	api := portalAPI(t)
	docs := do(api, http.MethodGet, "/docs/", "").Body.String()
	require.Equal(t, 1, strings.Count(docs, `<svg class="cy-wm cy-play" viewBox="0 0 344 64" width="129" height="24" role="img" aria-label="EVE-Cyno Data" focusable="false">`), "only the top bar plays the ignition")
	require.Equal(t, 3, strings.Count(docs, `<svg class="cy-wm`), "top bar, drawer head and footer carry the inline wordmark")
	require.Contains(t, docs, `<script src="/assets/`)
	require.Contains(t, docs, `/wordmark-once.js"></script></a>`, "the script follows the top bar wordmark")
	require.NotContains(t, docs, "lockup-data.svg", "the docs pages draw no lockup image")
	require.NotContains(t, docs, `class="lockup-img"`)
	require.NotContains(t, docs, `alt="EVE-CYNO DATA"`)
	page := do(api, http.MethodGet, "/", "").Body.String()
	require.Contains(t, page, `<svg class="cy-wm cy-play" viewBox="0 0 344 64" width="129" height="24" role="img" aria-label="EVE-Cyno Data" focusable="false">`, "the home page header carries the inline CYNO wordmark")
	require.NotContains(t, page, "lockup-data.svg", "the home page draws no lockup image")
	require.NotContains(t, page, `class="lockup-img"`)
	m := regexp.MustCompile(`href="(/assets/[^"]+/favicon-small\.svg)"`).FindStringSubmatch(page)
	require.NotNil(t, m, "the head links favicon-small.svg")
	rec := do(api, http.MethodGet, m[1], "")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `stroke-width="8"`, "the thicker 16 px cut")
}
