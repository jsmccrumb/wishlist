package server_test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jsmccrumb/wishlist/internal/auth"
	"github.com/jsmccrumb/wishlist/internal/config"
	"github.com/jsmccrumb/wishlist/internal/server"
	"github.com/jsmccrumb/wishlist/internal/store"
)

func newTestServer(t *testing.T, basePath string, noEnv bool) (*httptest.Server, store.Store) {
	t.Helper()
	cfg := config.Config{
		ListenAddr: ":0",
		BasePath:   config.NormalizeBasePath(basePath),
		NoEnv:      noEnv,
	}
	st := store.NewGraphStore()
	srv, err := server.New(cfg, st, nil)
	if err != nil {
		t.Fatalf("server.New failed: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func readBody(t *testing.T, r *http.Response) string {
	t.Helper()
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("ReadAll failed: %v", err)
	}
	return string(b)
}

func extractHiddenCSRF(body string) string {
	marker := `name="_csrf" value="`
	idx := strings.Index(body, marker)
	if idx == -1 {
		return ""
	}
	rest := body[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end == -1 {
		return ""
	}
	return rest[:end]
}

func extractBodyCSRF(body string) string {
	marker := `"X-CSRF-Token": "`
	idx := strings.Index(body, marker)
	if idx == -1 {
		marker = `"X-CSRF-Token":"`
		idx = strings.Index(body, marker)
	}
	if idx == -1 {
		return ""
	}
	rest := body[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end == -1 {
		return ""
	}
	return rest[:end]
}

func signUpClient(t *testing.T, ts *httptest.Server, prefix string, c *http.Client, username, pass string) {
	t.Helper()
	r, err := c.Get(ts.URL + prefix + "/signup")
	if err != nil {
		t.Fatalf("GET /signup failed: %v", err)
	}
	body := readBody(t, r)
	csrf := extractHiddenCSRF(body)
	resp, err := c.PostForm(ts.URL+prefix+"/signup", url.Values{
		"_csrf":    {csrf},
		"username": {username},
		"password": {pass},
	})
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("POST /signup failed: %v %v", resp, err)
	}
	resp.Body.Close()
}

// @spec AUTH-001, AUTH-002, AUTH-003, AUTH-004, AUTH-005, AUTH-006, AUTH-007, AUTH-008, AUTH-009, AUTH-013
func TestAuthSpecs(t *testing.T) {
	ts, _ := newTestServer(t, "/wishlist", true)
	c := newClient(t)

	for _, path := range []string{"/wishlist/healthz", "/healthz"} {
		resp, err := c.Get(ts.URL + path)
		if err != nil || resp.StatusCode != http.StatusOK || readBody(t, resp) != "ok" {
			t.Fatalf("expected 200 ok on %s", path)
		}
	}

	resp, _ := c.Get(ts.URL + "/wishlist/shopping")
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/wishlist/login?next=%2Fwishlist%2Fshopping" {
		t.Fatalf("expected redirect to login preserving ?next=, got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp.Body.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/wishlist/shopping", nil)
	req.Header.Set("HX-Request", "true")
	resp, _ = c.Do(req)
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("HX-Redirect") != "/wishlist/login" {
		t.Fatalf("expected 401 + HX-Redirect, got %d %q", resp.StatusCode, resp.Header.Get("HX-Redirect"))
	}
	resp.Body.Close()

	resp, _ = c.PostForm(ts.URL+"/wishlist/signup", url.Values{"username": {"alice"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on missing pre-auth CSRF, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	rGet, _ := c.Get(ts.URL + "/wishlist/signup?next=/wishlist/shopping")
	body := readBody(t, rGet)
	csrf := extractHiddenCSRF(body)
	if !strings.Contains(body, `/wishlist/login?next=`) {
		t.Fatalf("expected ?next= link preserved on signup page")
	}

	r422, _ := c.PostForm(ts.URL+"/wishlist/signup", url.Values{
		"_csrf": {csrf}, "username": {"Alice"}, "password": {"short"},
	})
	if r422.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on short password, got %d", r422.StatusCode)
	}
	r422.Body.Close()

	rOK, _ := c.PostForm(ts.URL+"/wishlist/signup", url.Values{
		"_csrf": {csrf}, "username": {"Alice"}, "password": {"password123"}, "next": {"https://evil.com"},
	})
	if rOK.StatusCode != http.StatusFound || rOK.Header.Get("Location") != "/wishlist/" {
		t.Fatalf("expected fallback redirect to /wishlist/, got %d %q", rOK.StatusCode, rOK.Header.Get("Location"))
	}
	found400Day := false
	for _, ck := range rOK.Cookies() {
		if ck.Name == auth.SessionCookieName && ck.MaxAge == 400*24*3600 {
			found400Day = true
		}
	}
	if !found400Day {
		t.Fatalf("expected wl_session cookie with 400-day MaxAge")
	}
	rOK.Body.Close()

	rAuthedLogin, _ := c.Get(ts.URL + "/wishlist/login")
	if rAuthedLogin.StatusCode != http.StatusFound || rAuthedLogin.Header.Get("Location") != "/wishlist/" {
		t.Fatalf("expected authed GET /login -> 302 /wishlist/, got %d %q", rAuthedLogin.StatusCode, rAuthedLogin.Header.Get("Location"))
	}
	rAuthedLogin.Body.Close()

	rHomeOnboarding, _ := c.Get(ts.URL + "/wishlist/")
	if rHomeOnboarding.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 onboarding page when user has no lists, got %d", rHomeOnboarding.StatusCode)
	}
	if rHomeOnboarding.Header.Get("Cache-Control") != "no-store" || rHomeOnboarding.Header.Get("Vary") != "HX-Request" {
		t.Fatalf("expected Cache-Control: no-store & Vary: HX-Request")
	}
	// @spec AUTH-003: every interaction refreshes wl_session cookie for 400 days
	refreshedCookie := false
	for _, ck := range rHomeOnboarding.Cookies() {
		if ck.Name == auth.SessionCookieName && ck.MaxAge == 400*24*3600 {
			refreshedCookie = true
		}
	}
	if !refreshedCookie {
		t.Fatalf("expected interaction to refresh wl_session cookie to 400 days")
	}
	onboardingBody := readBody(t, rHomeOnboarding)
	if !strings.Contains(onboardingBody, "Create Your First Wish List") || !strings.Contains(onboardingBody, "how others will see your list") {
		t.Fatalf("expected onboarding copy on /, got %q", onboardingBody)
	}
	sessionCSRF := extractBodyCSRF(onboardingBody)

	rCreateFirst, _ := c.PostForm(ts.URL+"/wishlist/lists", url.Values{
		"_csrf": {sessionCSRF}, "title": {"Alice's Holiday List"},
	})
	if rCreateFirst.StatusCode != http.StatusFound || !strings.HasPrefix(rCreateFirst.Header.Get("Location"), "/wishlist/lists/") {
		t.Fatalf("expected 302 to /wishlist/lists/..., got %d %q", rCreateFirst.StatusCode, rCreateFirst.Header.Get("Location"))
	}
	rCreateFirst.Body.Close()

	rListRedirect, _ := c.Get(ts.URL + "/wishlist/")
	listLoc := rListRedirect.Header.Get("Location")
	rListRedirect.Body.Close()
	rList, _ := c.Get(ts.URL + listLoc)
	listBody := readBody(t, rList)
	if !strings.Contains(listBody, "Alice&#39;s Holiday List") && !strings.Contains(listBody, "Alice's Holiday List") {
		t.Fatalf("expected created list named Alice's Holiday List")
	}

	rBadCSRF, _ := c.PostForm(ts.URL+"/wishlist/logout", url.Values{})
	if rBadCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on missing session CSRF, got %d", rBadCSRF.StatusCode)
	}
	rBadCSRF.Body.Close()

	rLogout, _ := c.PostForm(ts.URL+"/wishlist/logout", url.Values{"_csrf": {sessionCSRF}})
	if rLogout.StatusCode != http.StatusFound || rLogout.Header.Get("Location") != "/wishlist/login" {
		t.Fatalf("expected 302 to /wishlist/login on logout, got %d %q", rLogout.StatusCode, rLogout.Header.Get("Location"))
	}
	rLogout.Body.Close()

	rLoginGet, _ := c.Get(ts.URL + "/wishlist/login?next=/wishlist/shopping")
	loginCSRF := extractHiddenCSRF(readBody(t, rLoginGet))
	rBadLogin, _ := c.PostForm(ts.URL+"/wishlist/login", url.Values{
		"_csrf": {loginCSRF}, "username": {"Alice"}, "password": {"wrongpass"},
	})
	if rBadLogin.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", rBadLogin.StatusCode)
	}
	rBadLogin.Body.Close()

	rGoodLogin, _ := c.PostForm(ts.URL+"/wishlist/login", url.Values{
		"_csrf": {loginCSRF}, "username": {"alice"}, "password": {"password123"}, "next": {"/wishlist/shopping"},
	})
	if rGoodLogin.StatusCode != http.StatusFound || rGoodLogin.Header.Get("Location") != "/wishlist/shopping" {
		t.Fatalf("expected 302 to /wishlist/shopping, got %d %q", rGoodLogin.StatusCode, rGoodLogin.Header.Get("Location"))
	}
	rGoodLogin.Body.Close()
}

// @spec LIST-001, LIST-002, LIST-003, LIST-006, LIST-007, LIST-015, LIST-016
// @spec CLAIM-005, CLAIM-006, CLAIM-008, CLAIM-011
// @spec AUTH-014, AUTH-015
// @spec UI-002, UI-004, UI-005, UI-006, UI-007, UI-008
func TestListsClaimsAndUISpecs(t *testing.T) {
	ts, st := newTestServer(t, "/", true)
	alice := newClient(t)
	bob := newClient(t)

	signUpClient(t, ts, "", alice, "Alice", "password123")
	signUpClient(t, ts, "", bob, "Bob", "password123")

	rCSS, _ := alice.Get(ts.URL + "/static/app.css")
	css := readBody(t, rCSS)
	if rCSS.StatusCode != http.StatusOK || !strings.Contains(css, `[data-theme="festive"]`) {
		t.Fatalf("expected embedded app.css with theme tokens")
	}
	rHTMX, _ := alice.Get(ts.URL + "/static/htmx.min.js")
	if rHTMX.StatusCode != http.StatusOK {
		t.Fatalf("expected embedded htmx.min.js")
	}
	rHTMX.Body.Close()

	rHome, _ := alice.Get(ts.URL + "/")
	homeHTML := readBody(t, rHome)
	aliceCSRF := extractBodyCSRF(homeHTML)
	rCreateList, _ := alice.PostForm(ts.URL+"/lists", url.Values{"_csrf": {aliceCSRF}, "title": {"Alice List"}})
	listPath := rCreateList.Header.Get("Location")
	rCreateList.Body.Close()
	rList, _ := alice.Get(ts.URL + listPath)
	listHTML := readBody(t, rList)
	aliceCSRF = extractBodyCSRF(listHTML)
	if !strings.Contains(listHTML, "My Lists") || !strings.Contains(listHTML, "Shopping") {
		t.Fatalf("expected My Lists and Shopping nav links")
	}

	reqSettings, _ := http.NewRequest(http.MethodPatch, ts.URL+listPath+"/settings", strings.NewReader("hide_claims=false"))
	reqSettings.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSettings.Header.Set("HX-Request", "true")
	reqSettings.Header.Set("X-CSRF-Token", aliceCSRF)
	rSettings, _ := alice.Do(reqSettings)
	if rSettings.StatusCode != http.StatusBadRequest || rSettings.Header.Get("HX-Reswap") != "none" {
		t.Fatalf("expected 400 + HX-Reswap: none on hide_claims mutation, got %d %q", rSettings.StatusCode, rSettings.Header.Get("HX-Reswap"))
	}
	rSettings.Body.Close()

	reqBadItem, _ := http.NewRequest(http.MethodPost, ts.URL+listPath+"/items", strings.NewReader("title=Test&url=javascript:alert(1)"))
	reqBadItem.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBadItem.Header.Set("HX-Request", "true")
	reqBadItem.Header.Set("X-CSRF-Token", aliceCSRF)
	rBadItem, _ := alice.Do(reqBadItem)
	badBody := readBody(t, rBadItem)
	if rBadItem.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(badBody, `class="error-text"`) {
		t.Fatalf("expected 422 inline error-text, got %d %q", rBadItem.StatusCode, badBody)
	}

	// @spec AUTH-014, AUTH-015, LIST-016, CLAIM-011
	rBadge, _ := alice.Get(ts.URL + "/admin/pending-badge")
	badgeHTML := readBody(t, rBadge)
	if rBadge.StatusCode != http.StatusOK || !strings.Contains(badgeHTML, ">1<") {
		t.Fatalf("expected admin pending badge with 1, got %d %q", rBadge.StatusCode, badgeHTML)
	}
	rBobShop, _ := bob.Get(ts.URL + "/shopping")
	if rBobShop.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for pending user on /shopping, got %d", rBobShop.StatusCode)
	}
	rBobShop.Body.Close()

	bobUser, _ := st.GetUserByUsername(t.Context(), "bob")
	reqApprove, _ := http.NewRequest(http.MethodPost, ts.URL+"/admin/users/"+bobUser.ID+"/approve", nil)
	reqApprove.Header.Set("HX-Request", "true")
	reqApprove.Header.Set("X-CSRF-Token", aliceCSRF)
	rApprove, _ := alice.Do(reqApprove)
	if rApprove.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on approve, got %d", rApprove.StatusCode)
	}
	rApprove.Body.Close()

	// @spec UI-004: user-level website theme via PATCH /settings/theme
	reqTheme, _ := http.NewRequest(http.MethodPatch, ts.URL+"/settings/theme", strings.NewReader("theme=festive"))
	reqTheme.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqTheme.Header.Set("HX-Request", "true")
	reqTheme.Header.Set("X-CSRF-Token", aliceCSRF)
	rTheme, _ := alice.Do(reqTheme)
	if rTheme.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on PATCH /settings/theme, got %d", rTheme.StatusCode)
	}
	rTheme.Body.Close()

	// @spec LIST-007, LIST-017: high_priority checkbox on add and star toggle via PATCH /items/{id}/priority
	reqHPItem, _ := http.NewRequest(http.MethodPost, ts.URL+listPath+"/items", strings.NewReader("title=Starred+Gift&high_priority=on"))
	reqHPItem.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqHPItem.Header.Set("HX-Request", "true")
	reqHPItem.Header.Set("X-CSRF-Token", aliceCSRF)
	rHPItem, _ := alice.Do(reqHPItem)
	hpBody := readBody(t, rHPItem)
	if rHPItem.StatusCode != http.StatusOK || !strings.Contains(hpBody, `aria-pressed="true"`) || !strings.Contains(hpBody, "★") {
		t.Fatalf("expected high-priority star card, got %d %q", rHPItem.StatusCode, hpBody)
	}
	aliceUser, _ := st.GetUserByUsername(t.Context(), "alice")
	aliceListView, _ := st.GetOwnerListView(t.Context(), aliceUser.ID, strings.TrimPrefix(listPath, "/lists/"))
	if len(aliceListView.Items) == 0 || !aliceListView.Items[0].HighPriority {
		t.Fatalf("expected HighPriority=true on created item")
	}
	itemID := aliceListView.Items[0].ID
	reqToggle, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/"+itemID+"/priority", nil)
	reqToggle.Header.Set("HX-Request", "true")
	reqToggle.Header.Set("X-CSRF-Token", aliceCSRF)
	rToggle, _ := alice.Do(reqToggle)
	toggleBody := readBody(t, rToggle)
	if rToggle.StatusCode != http.StatusOK || !strings.Contains(toggleBody, `aria-pressed="false"`) || !strings.Contains(toggleBody, "☆") {
		t.Fatalf("expected toggled unfilled star, got %d %q", rToggle.StatusCode, toggleBody)
	}
	rAfterTheme, _ := alice.Get(ts.URL + "/shopping")
	if !strings.Contains(readBody(t, rAfterTheme), `data-theme="festive"`) {
		t.Fatalf("expected website-wide data-theme=festive on /shopping")
	}

	rBobShop2, _ := bob.Get(ts.URL + "/shopping")
	if rBobShop2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /shopping for approved Bob, got %d", rBobShop2.StatusCode)
	}
	rBobShop2.Body.Close()

	// @spec LIST-007: add-item form renders with 2xx-only reset handling
	rListPage, _ := alice.Get(ts.URL + listPath)
	listPageBody := readBody(t, rListPage)
	if !strings.Contains(listPageBody, `add-item-form`) || !strings.Contains(listPageBody, `htmx:afterRequest`) {
		t.Fatalf("expected add-item-form and htmx:afterRequest reset handler in list page")
	}

	// @spec LIST-018, LIST-015: editable item link ([Add Link] / [Edit Link], validation, clear, 403/404)
	if !strings.Contains(hpBody, `>Add Link</button>`) {
		t.Fatalf("expected Add Link button on item without URL, got %q", hpBody)
	}
	rURLEdit, _ := alice.Get(ts.URL + "/items/" + itemID + "/url/edit")
	urlEditBody := readBody(t, rURLEdit)
	if rURLEdit.StatusCode != http.StatusOK || !strings.Contains(urlEditBody, `name="url"`) {
		t.Fatalf("expected 200 and url input on GET /items/{id}/url/edit, got %d %q", rURLEdit.StatusCode, urlEditBody)
	}

	// Invalid URL returns 422 inline error targeting #item-url-error-{id}
	reqBadURL, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/"+itemID+"/url", strings.NewReader("url=javascript:alert(1)"))
	reqBadURL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBadURL.Header.Set("HX-Request", "true")
	reqBadURL.Header.Set("X-CSRF-Token", aliceCSRF)
	rBadURL, _ := alice.Do(reqBadURL)
	badURLBody := readBody(t, rBadURL)
	if rBadURL.StatusCode != http.StatusUnprocessableEntity || rBadURL.Header.Get("HX-Retarget") != "#item-url-error-"+itemID {
		t.Fatalf("expected 422 inline error for invalid url, got %d retarget=%q body=%q", rBadURL.StatusCode, rBadURL.Header.Get("HX-Retarget"), badURLBody)
	}

	// Valid URL updates item and renders Edit Link button
	reqSetURL, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/"+itemID+"/url", strings.NewReader("url=https%3A%2F%2Fexample.com%2Fgift"))
	reqSetURL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSetURL.Header.Set("HX-Request", "true")
	reqSetURL.Header.Set("X-CSRF-Token", aliceCSRF)
	rSetURL, _ := alice.Do(reqSetURL)
	setURLBody := readBody(t, rSetURL)
	if rSetURL.StatusCode != http.StatusOK || !strings.Contains(setURLBody, `https://example.com/gift`) || !strings.Contains(setURLBody, `>Edit Link</button>`) {
		t.Fatalf("expected 200 with link and Edit Link button, got %d %q", rSetURL.StatusCode, setURLBody)
	}

	// Non-owner cannot edit link (403) and missing item returns 404
	rBobHTML, _ := bob.Get(ts.URL + "/shopping")
	bobCSRF := extractBodyCSRF(readBody(t, rBobHTML))
	reqBobURL, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/"+itemID+"/url", strings.NewReader("url=https%3A%2F%2Fevil.example"))
	reqBobURL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBobURL.Header.Set("X-CSRF-Token", bobCSRF)
	rBobURL, _ := bob.Do(reqBobURL)
	rBobURL.Body.Close()
	if rBobURL.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner PATCH /items/{id}/url, got %d", rBobURL.StatusCode)
	}
	reqMissingURL, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/nonexistent/url", strings.NewReader("url=https%3A%2F%2Fexample.com"))
	reqMissingURL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqMissingURL.Header.Set("X-CSRF-Token", aliceCSRF)
	rMissingURL, _ := alice.Do(reqMissingURL)
	rMissingURL.Body.Close()
	if rMissingURL.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for missing item PATCH /items/{id}/url, got %d", rMissingURL.StatusCode)
	}

	// Clearing URL restores Add Link button
	reqClearURL, _ := http.NewRequest(http.MethodPatch, ts.URL+"/items/"+itemID+"/url", strings.NewReader("url="))
	reqClearURL.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqClearURL.Header.Set("HX-Request", "true")
	reqClearURL.Header.Set("X-CSRF-Token", aliceCSRF)
	rClearURL, _ := alice.Do(reqClearURL)
	clearURLBody := readBody(t, rClearURL)
	if rClearURL.StatusCode != http.StatusOK || strings.Contains(clearURLBody, "<a ") || !strings.Contains(clearURLBody, `>Add Link</button>`) {
		t.Fatalf("expected 200 with no anchor and Add Link button, got %d %q", rClearURL.StatusCode, clearURLBody)
	}
}
