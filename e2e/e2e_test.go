package e2e_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/cucumber/godog"
	"github.com/google/uuid"
	"github.com/playwright-community/playwright-go"
)

// @spec E2E-001, E2E-002
type actor struct {
	name     string
	username string
	pass     string
	ctx      playwright.BrowserContext
	page     playwright.Page
}

type world struct {
	baseURL    string
	browser    playwright.Browser
	actors     map[string]*actor
	admin      *actor
	inviteURL  string
	listURL    string
	proxyURL   string
}

func (w *world) actor(name string) (*actor, error) {
	if a, ok := w.actors[name]; ok {
		return a, nil
	}
	bctx, err := w.browser.NewContext()
	if err != nil {
		return nil, err
	}
	page, err := bctx.NewPage()
	if err != nil {
		return nil, err
	}
	uid := uuid.NewString()[:8]
	a := &actor{
		name:     name,
		username: fmt.Sprintf("%s_%s", name, uid),
		pass:     "password123",
		ctx:      bctx,
		page:     page,
	}
	w.actors[name] = a
	return a, nil
}

func (w *world) signUpActorRaw(name string) (*actor, error) {
	a, err := w.actor(name)
	if err != nil {
		return nil, err
	}
	if _, err := a.page.Goto(w.baseURL + "/signup"); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`input[name="username"]`).Fill(a.username); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`input[name="password"]`).Fill(a.pass); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`button[type="submit"]`).Click(); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`#create-first-list-form input[name="title"]`).WaitFor(); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`#create-first-list-form input[name="title"]`).Fill(a.username + "'s List"); err != nil {
		return nil, err
	}
	if err := a.page.Locator(`#create-first-list-form button[type="submit"]`).Click(); err != nil {
		return nil, err
	}
	if err := a.page.WaitForURL("**/lists/**"); err != nil {
		return nil, err
	}
	return a, nil
}

func (w *world) signUpActor(name string) error {
	a, err := w.signUpActorRaw(name)
	if err != nil {
		return err
	}
	if w.admin != nil && name != "Admin" {
		if err := w.approveViaAdmin(a.username); err != nil {
			return err
		}
		_, err = a.page.Reload()
		return err
	}
	return nil
}

func (w *world) approveViaAdmin(username string) error {
	if w.admin == nil {
		return fmt.Errorf("suite admin not initialized")
	}
	if _, err := w.admin.page.Goto(w.baseURL + "/admin/users"); err != nil {
		return err
	}
	row := w.admin.page.Locator(fmt.Sprintf(`[data-pending-user]:has-text("%s")`, username))
	if err := row.WaitFor(); err != nil {
		return err
	}
	if err := row.Locator(`button:has-text("Approve")`).Click(); err != nil {
		return err
	}
	return row.WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached})
}

func (w *world) firstUserSignsUpAsAdmin() error {
	a, err := w.signUpActorRaw("Admin")
	if err != nil {
		return err
	}
	w.admin = a
	return w.admin.page.Locator(`a:has-text("Approve Users")`).WaitFor()
}

func (w *world) secondUserSignsUp(name string) error {
	_, err := w.signUpActorRaw(name)
	return err
}

func (w *world) pendingUserCanAddItemsButNotShareOrShop(name string) error {
	a := w.actors[name]
	if err := a.page.Locator(`#add-item-form input[name="title"]`).Fill("My Provisional Gift"); err != nil {
		return err
	}
	if err := a.page.Locator(`#add-item-form button[type="submit"]`).Click(); err != nil {
		return err
	}
	if err := a.page.Locator(`#owner-items :text("My Provisional Gift")`).WaitFor(); err != nil {
		return err
	}
	if err := a.page.Locator(`:text("Pending admin approval")`).WaitFor(); err != nil {
		return err
	}
	cnt, err := a.page.Locator(`#invite-link-input`).Count()
	if err != nil || cnt != 0 {
		return fmt.Errorf("expected no invite-link-input for pending user, count=%d err=%v", cnt, err)
	}
	resp, err := a.page.Goto(w.baseURL + "/shopping")
	if err != nil {
		return err
	}
	if resp.Status() != 403 {
		return fmt.Errorf("expected 403 on /shopping for pending user, got %d", resp.Status())
	}
	return nil
}

func (w *world) adminWindowRegainsFocus() error {
	if _, err := w.admin.page.Evaluate(`() => window.dispatchEvent(new Event('focus'))`, nil); err != nil {
		return err
	}
	return nil
}

func (w *world) adminBadgeShows(expected string) error {
	return w.admin.page.Locator(fmt.Sprintf(`#admin-pending-badge:has-text("%s")`, expected)).WaitFor()
}

func (w *world) adminApprovesOnAdminPage(name string) error {
	a := w.actors[name]
	return w.approveViaAdmin(a.username)
}

func (w *world) adminBadgeClearsAndUserUnlocked(name string) error {
	if _, err := w.admin.page.WaitForFunction(`() => { const b = document.querySelector('#admin-pending-badge'); return b && b.textContent.trim() === ''; }`, nil); err != nil {
		return err
	}
	a := w.actors[name]
	if _, err := a.page.Goto(w.baseURL + "/shopping"); err != nil {
		return err
	}
	if err := a.page.Locator(`h1:has-text("All shared lists")`).WaitFor(); err != nil {
		return err
	}
	if _, err := a.page.Goto(w.baseURL + "/"); err != nil {
		return err
	}
	return a.page.Locator(`#invite-link-input`).WaitFor()
}

func (w *world) bobSeesPendingUntilApproved() error {
	b := w.actors["Bob"]
	if err := b.page.Locator(`:text("pending admin approval")`).WaitFor(); err != nil {
		return err
	}
	return w.approveViaAdmin(b.username)
}

func (w *world) bobRevisitsInviteAfterApproval() error {
	b := w.actors["Bob"]
	_, err := b.page.Goto(w.inviteURL)
	return err
}

func (w *world) aliceHasSignedUp() error {
	if err := w.signUpActor("Alice"); err != nil {
		return err
	}
	a := w.actors["Alice"]
	w.listURL = a.page.URL()
	inv, err := a.page.Locator("#invite-link-input").InputValue()
	if err != nil {
		return err
	}
	w.inviteURL = inv
	return nil
}

func (w *world) signedOutBobVisitsInvite() error {
	b, err := w.actor("Bob")
	if err != nil {
		return err
	}
	_, err = b.page.Goto(w.inviteURL)
	return err
}

func (w *world) bobRedirectedToLoginPreservingNext() error {
	b := w.actors["Bob"]
	if err := b.page.WaitForURL("**/login?next=*"); err != nil {
		return fmt.Errorf("expected /login?next=..., got %s: %w", b.page.URL(), err)
	}
	return nil
}

func (w *world) bobNavigatesToSignupAndRegisters(name string) error {
	b := w.actors["Bob"]
	if err := b.page.Locator(`a[href*="/signup?next="]`).Click(); err != nil {
		return err
	}
	if err := b.page.WaitForURL("**/signup?next=*"); err != nil {
		return err
	}
	if err := b.page.Locator(`input[name="username"]`).Fill(b.username); err != nil {
		return err
	}
	if err := b.page.Locator(`input[name="password"]`).Fill(b.pass); err != nil {
		return err
	}
	return b.page.Locator(`button[type="submit"]`).Click()
}

func (w *world) bobLandsOnAliceList() error {
	b := w.actors["Bob"]
	return b.page.WaitForURL(w.listURL)
}

func (w *world) addItemAsAlice(title string, highPriority bool, notes string) error {
	a := w.actors["Alice"]
	if _, err := a.page.Goto(w.listURL); err != nil {
		return err
	}
	if err := a.page.Locator(`#add-item-form input[name="title"]`).Fill(title); err != nil {
		return err
	}
	if highPriority {
		if err := a.page.Locator(`#add-item-form input[name="high_priority"]`).Check(); err != nil {
			return err
		}
	}
	if notes != "" {
		if err := a.page.Locator(`#add-item-form textarea[name="notes"]`).Fill(notes); err != nil {
			return err
		}
	}
	if err := a.page.Locator(`#add-item-form button[type="submit"]`).Click(); err != nil {
		return err
	}
	return a.page.Locator(fmt.Sprintf(`#owner-items :text("%s")`, title)).WaitFor()
}

func (w *world) aliceOwnsListWithItem(title string) error {
	if err := w.aliceHasSignedUp(); err != nil {
		return err
	}
	return w.addItemAsAlice(title, false, "")
}

func (w *world) aliceOwnsListWithItemNotes(title, notes string) error {
	if err := w.aliceHasSignedUp(); err != nil {
		return err
	}
	return w.addItemAsAlice(title, false, notes)
}

func (w *world) aliceOwnsListWithPriorityItems(t1, t2 string) error {
	if err := w.aliceHasSignedUp(); err != nil {
		return err
	}
	if err := w.addItemAsAlice(t1, true, ""); err != nil {
		return err
	}
	return w.addItemAsAlice(t2, false, "")
}

func (w *world) aliceTogglesPriorityStar(title string) error {
	a := w.actors["Alice"]
	card := a.page.Locator(fmt.Sprintf(`#owner-items .item-card:has-text("%s")`, title))
	return card.Locator(`button[data-priority-toggle]`).Click()
}

func (w *world) itemShowsFilledPriorityStar(title string) error {
	a := w.actors["Alice"]
	card := a.page.Locator(fmt.Sprintf(`#owner-items .item-card:has-text("%s")`, title))
	return card.Locator(`button[data-priority-toggle][aria-pressed="true"]:has-text("★")`).WaitFor()
}

func (w *world) actorsViewAliceList(names ...string) error {
	for _, name := range names {
		if err := w.signUpActor(name); err != nil {
			return err
		}
		a := w.actors[name]
		if _, err := a.page.Goto(w.inviteURL); err != nil {
			return err
		}
		if err := a.page.WaitForURL(w.listURL); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) actorClaimsItem(name, title string) error {
	a := w.actors[name]
	btn := a.page.Locator(fmt.Sprintf(`#available-items .item-card:has-text("%s") button:has-text("Claim this gift")`, title)).First()
	return btn.Click()
}

func (w *world) actorClaimsItemAndWaits(name, title string) error {
	if err := w.actorClaimsItem(name, title); err != nil {
		return err
	}
	return w.itemMovesToClaimedDrawer(title, name)
}

func (w *world) itemMovesToClaimedDrawer(title, name string) error {
	a := w.actors[name]
	return a.page.Locator(fmt.Sprintf(`#claimed-drawer :text("%s")`, title)).WaitFor()
}

func (w *world) aliceRefreshesAndSeesNoClaims() error {
	a := w.actors["Alice"]
	if _, err := a.page.Reload(); err != nil {
		return err
	}
	cnt, err := a.page.Locator(`#owner-items [data-claim-indicator], #owner-items :text("Claimed by")`).Count()
	if err != nil {
		return err
	}
	if cnt != 0 {
		return fmt.Errorf("expected 0 claim indicators on owner list, got %d", cnt)
	}
	return nil
}

func (w *world) carolSeesToastAndCardDisappears(toast, title string) error {
	c := w.actors["Carol"]
	if err := c.page.Locator(fmt.Sprintf(`#toast-container :text("%s")`, toast)).WaitFor(); err != nil {
		return err
	}
	return c.page.Locator(fmt.Sprintf(`#available-items :text("%s")`, title)).WaitFor(playwright.LocatorWaitForOptions{
		State: playwright.WaitForSelectorStateDetached,
	})
}

func (w *world) bobHasClaimedItem(title string) error {
	if err := w.actorsViewAliceList("Bob"); err != nil {
		return err
	}
	if err := w.actorClaimsItem("Bob", title); err != nil {
		return err
	}
	return w.itemMovesToClaimedDrawer(title, "Bob")
}

func (w *world) aliceEditsNotesInline(title, newNotes string) error {
	a := w.actors["Alice"]
	card := a.page.Locator(fmt.Sprintf(`#owner-items .item-card:has-text("%s")`, title))
	if err := card.Locator(`button:has-text("Edit notes")`).Click(); err != nil {
		return err
	}
	if err := card.Locator(`textarea[name="notes"]`).Fill(newNotes); err != nil {
		return err
	}
	if err := card.Locator(`button:has-text("Save")`).Click(); err != nil {
		return err
	}
	return card.Locator(fmt.Sprintf(`:text("%s")`, newNotes)).WaitFor()
}

func (w *world) actorRefreshesAliceList(name string) error {
	a := w.actors[name]
	_, err := a.page.Reload()
	return err
}

func (w *world) bobSeesBadgeOnItem(badge, title string) error {
	b := w.actors["Bob"]
	return b.page.Locator(fmt.Sprintf(`#claimed-drawer .item-card:has-text("%s"):has-text("%s")`, title, badge)).WaitFor()
}

func (w *world) aliceRemovesItem(title string) error {
	a := w.actors["Alice"]
	card := a.page.Locator(fmt.Sprintf(`#owner-items .item-card:has-text("%s")`, title))
	if err := card.Locator(`button:has-text("Remove")`).Click(); err != nil {
		return err
	}
	return card.WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached})
}

func (w *world) bobUnclaimsItem(title string) error {
	b := w.actors["Bob"]
	card := b.page.Locator(fmt.Sprintf(`#claimed-drawer .item-card:has-text("%s")`, title))
	return card.Locator(`button:has-text("Unclaim")`).Click()
}

func (w *world) itemHiddenFromBoth(title string) error {
	b := w.actors["Bob"]
	if err := b.page.Locator(fmt.Sprintf(`#claimed-drawer :text("%s")`, title)).WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached}); err != nil {
		return err
	}
	if err := b.page.Locator(fmt.Sprintf(`#available-items :text("%s")`, title)).WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached}); err != nil {
		return err
	}
	a := w.actors["Alice"]
	_, _ = a.page.Reload()
	return a.page.Locator(fmt.Sprintf(`#owner-items :text("%s")`, title)).WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached})
}

func (w *world) carolSeesRemainingSlot(title string, rem int) error {
	c := w.actors["Carol"]
	return c.page.Locator(fmt.Sprintf(`#available-items .item-card:has-text("%s"):has-text("%d left")`, title, rem)).WaitFor()
}

func (w *world) itemDisappearsFromCarolAvailable(title string) error {
	c := w.actors["Carol"]
	return c.page.Locator(fmt.Sprintf(`#available-items .item-card:has-text("%s")`, title)).WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached})
}

func (w *world) bobOpensShoppingAndClaimsIntoClaimed(title string) error {
	b := w.actors["Bob"]
	if _, err := b.page.Goto(w.baseURL + "/shopping"); err != nil {
		return err
	}
	btn := b.page.Locator(fmt.Sprintf(`.shopping-person-section .item-card:has-text("%s") button:has-text("Claim this gift")`, title)).First()
	if err := btn.Click(); err != nil {
		return err
	}
	if err := b.page.Locator(fmt.Sprintf(`#shopping-claimed-section .claimed-gift-card:has-text("%s")`, title)).WaitFor(); err != nil {
		return err
	}
	// Verify "Available gifts" -> "All gifts" toggle shows claimed items without claim button
	toggle := b.page.Locator(`#shopping-all-gifts-toggle:has-text("Available gifts")`)
	if err := toggle.Click(); err != nil {
		return err
	}
	if err := b.page.Locator(`#shopping-all-gifts-toggle:has-text("All gifts")`).WaitFor(); err != nil {
		return err
	}
	if err := b.page.Locator(fmt.Sprintf(`.shopping-items-all .is-claimed-muted:has-text("%s"):has-text("Claimed")`, title)).WaitFor(); err != nil {
		return err
	}
	// Toggle back to Available gifts (default off)
	return b.page.Locator(`#shopping-all-gifts-toggle`).Click()
}

func (w *world) bobMarksBoughtAndWrappedInShopping(title string) error {
	b := w.actors["Bob"]
	card := b.page.Locator(fmt.Sprintf(`#shopping-claimed-section .claimed-gift-card:has-text("%s")`, title))
	if err := card.Locator(`button:has-text("Bought")`).Click(); err != nil {
		return err
	}
	if err := card.Locator(`button[aria-pressed="true"]:has-text("Bought")`).WaitFor(); err != nil {
		return err
	}
	if err := card.Locator(`button:has-text("Wrapped")`).Click(); err != nil {
		return err
	}
	return card.Locator(`button[aria-pressed="true"]:has-text("Wrapped")`).WaitFor()
}

func (w *world) aliceChangesThemeGearRevokesAndTogglesInvites() error {
	a := w.actors["Alice"]
	if _, err := a.page.Goto(w.listURL); err != nil {
		return err
	}
	if err := a.page.Locator(`summary[aria-label="Theme settings"]`).Click(); err != nil {
		return err
	}
	if err := a.page.Locator(`.settings-popover button:has-text("Festive")`).Click(); err != nil {
		return err
	}
	if err := a.page.Locator(`body[data-theme="festive"]`).WaitFor(); err != nil {
		return err
	}
	if err := a.page.Locator(`summary:has-text("List Settings")`).Click(); err != nil {
		return err
	}
	bobRow := a.page.Locator(`#viewer-row-list [data-viewer-row]:has-text("Bob")`)
	if err := bobRow.Locator(`button:has-text("Revoke")`).Click(); err != nil {
		return err
	}
	if err := bobRow.WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached}); err != nil {
		return err
	}
	// Toggle invites off then back on
	if _, err := a.page.Locator(`select[name="invites_enabled"]`).SelectOption(playwright.SelectOptionValues{Values: &[]string{"false"}}); err != nil {
		return err
	}
	if err := a.page.Locator(`#settings-form button[type="submit"]`).Click(); err != nil {
		return err
	}
	if err := a.page.Locator(`summary:has-text("List Settings")`).WaitFor(); err != nil {
		return err
	}
	if err := a.page.Locator(`summary:has-text("List Settings")`).Click(); err != nil {
		return err
	}
	if _, err := a.page.Locator(`select[name="invites_enabled"]`).SelectOption(playwright.SelectOptionValues{Values: &[]string{"true"}}); err != nil {
		return err
	}
	if err := a.page.Locator(`#settings-form button[type="submit"]`).Click(); err != nil {
		return err
	}
	return a.page.Locator(`summary:has-text("List Settings")`).WaitFor()
}

func (w *world) bobSeesExpiredInviteLink() error {
	b := w.actors["Bob"]
	if _, err := b.page.Goto(w.inviteURL); err != nil {
		return err
	}
	return b.page.Locator(`:text("This link is expired, ask for a new one")`).WaitFor()
}

func (w *world) aliceRegeneratesInviteLink() error {
	a := w.actors["Alice"]
	if _, err := a.page.Goto(w.listURL); err != nil {
		return err
	}
	if err := a.page.Locator(`summary:has-text("List Settings")`).Click(); err != nil {
		return err
	}
	oldInvite := w.inviteURL
	if err := a.page.Locator(`button:has-text("Regenerate Invite")`).Click(); err != nil {
		return err
	}
	if _, err := a.page.WaitForFunction(fmt.Sprintf(`() => document.querySelector('#invite-link-input')?.value !== %q`, oldInvite), nil); err != nil {
		return err
	}
	newInv, err := a.page.Locator("#invite-link-input").InputValue()
	if err != nil {
		return err
	}
	w.inviteURL = newInv
	return nil
}

func (w *world) bobRejoinsUsingNewInviteLink() error {
	b := w.actors["Bob"]
	if _, err := b.page.Goto(w.inviteURL); err != nil {
		return err
	}
	return b.page.WaitForURL(w.listURL)
}

func (w *world) bobSeesAccessRevokedAndReleased(purchasedTitle, releasedTitle string) error {
	b := w.actors["Bob"]
	if _, err := b.page.Goto(w.baseURL + "/shopping"); err != nil {
		return err
	}
	if err := b.page.Locator(fmt.Sprintf(`.claimed-gift-card:has-text("%s"):has-text("Access revoked")`, purchasedTitle)).WaitFor(); err != nil {
		return err
	}
	return b.page.Locator(fmt.Sprintf(`.claimed-gift-card:has-text("%s")`, releasedTitle)).WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateDetached})
}

func (w *world) bobCollapsesAliceAndRefreshes() error {
	b := w.actors["Bob"]
	toggle := b.page.Locator(`.shopping-person-section:has-text("Alice") button[data-collapse-toggle]`)
	if err := toggle.Click(); err != nil {
		return err
	}
	if _, err := b.page.Reload(); err != nil {
		return err
	}
	return nil
}

func (w *world) aliceRemainsCollapsed() error {
	b := w.actors["Bob"]
	sec := b.page.Locator(`.shopping-person-section:has-text("Alice") .shopping-person-body`)
	return sec.WaitFor(playwright.LocatorWaitForOptions{State: playwright.WaitForSelectorStateHidden})
}

func (w *world) aliceCreatesPrivateRecipientList(recipient string) error {
	a := w.actors["Alice"]
	if err := a.page.Locator(`summary:has-text("+ New List")`).Click(); err != nil {
		return err
	}
	if err := a.page.Locator(`#new-list-form input[name="title"]`).Fill(recipient); err != nil {
		return err
	}
	if err := a.page.Locator(`#new-list-form button[type="submit"]`).Click(); err != nil {
		return err
	}
	return a.page.Locator(fmt.Sprintf(`h1:has-text("%s")`, recipient)).WaitFor()
}

func (w *world) listCreatedPrivateWithoutClaims(recipient string) error {
	a := w.actors["Alice"]
	cnt, err := a.page.Locator(`#owner-items [data-claim-indicator]`).Count()
	if err != nil || cnt != 0 {
		return fmt.Errorf("expected private list with 0 claim indicators, got %d %v", cnt, err)
	}
	return nil
}

// @spec E2E-001, E2E-002, E2E-003, E2E-004, E2E-005, E2E-006, E2E-007
func TestE2EFeatures(t *testing.T) {
	port := os.Getenv("E2E_PORT")
	if port == "" {
		port = "8043"
	}
	baseURL := "http://127.0.0.1:" + port

	tmpBin := filepath.Join(t.TempDir(), "wishlist-e2e")
	buildCmd := exec.Command("go", "build", "-o", tmpBin, "../cmd/wishlist")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build wishlist binary: %v\n%s", err, out)
	}

	srvCmd := exec.Command(tmpBin, "-no-env")
	srvCmd.Env = append(os.Environ(), "LISTEN_ADDR=:"+port, "BASE_URL="+baseURL)
	if err := srvCmd.Start(); err != nil {
		t.Fatalf("failed to start wishlist server: %v", err)
	}
	defer func() {
		_ = srvCmd.Process.Kill()
		_ = srvCmd.Wait()
	}()

	ready := false
	for i := 0; i < 40; i++ {
		if resp, err := http.Get(baseURL + "/healthz"); err == nil && resp.StatusCode == http.StatusOK {
			resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("wishlist server failed to become ready on %s/healthz", baseURL)
	}

	pw, err := playwright.Run()
	if err != nil {
		t.Fatalf("playwright.Run failed: %v", err)
	}
	defer pw.Stop()

	headless := os.Getenv("E2E_HEADLESS") != "false"
	browser, err := pw.Firefox.Launch(playwright.BrowserTypeLaunchOptions{
		Headless: playwright.Bool(headless),
	})
	if err != nil {
		t.Fatalf("Firefox.Launch failed: %v", err)
	}
	defer browser.Close()

	var suiteAdmin *actor
	suite := godog.TestSuite{
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			w := &world{
				baseURL: baseURL,
				browser: browser,
				actors:  make(map[string]*actor),
				admin:   suiteAdmin,
			}
			sc.After(func(ctx context.Context, sc *godog.Scenario, err error) (context.Context, error) {
				if w.admin != nil && suiteAdmin == nil {
					suiteAdmin = w.admin
				}
				for name, a := range w.actors {
					if a == suiteAdmin || name == "Admin" {
						continue
					}
					_ = a.ctx.Close()
				}
				return ctx, nil
			})

			sc.Step(`^the first user signs up as Admin$`, w.firstUserSignsUpAsAdmin)
			sc.Step(`^a second user "([^"]*)" signs up$`, w.secondUserSignsUp)
			sc.Step(`^"([^"]*)" can add items to their own list but cannot share or view Shopping$`, w.pendingUserCanAddItemsButNotShareOrShop)
			sc.Step(`^the Admin window regains focus$`, w.adminWindowRegainsFocus)
			sc.Step(`^the Admin pending badge shows "([^"]*)"$`, w.adminBadgeShows)
			sc.Step(`^the Admin approves "([^"]*)" on the admin approval page$`, w.adminApprovesOnAdminPage)
			sc.Step(`^the Admin pending badge clears and "([^"]*)" can access Shopping and sharing$`, w.adminBadgeClearsAndUserUnlocked)

			sc.Step(`^Alice has signed up and owns a wish list$`, w.aliceHasSignedUp)
			sc.Step(`^signed-out Bob visits Alice's invite link$`, w.signedOutBobVisitsInvite)
			sc.Step(`^Bob is redirected to the login page preserving the invite destination$`, w.bobRedirectedToLoginPreservingNext)
			sc.Step(`^Bob navigates to sign up and registers as "([^"]*)"$`, w.bobNavigatesToSignupAndRegisters)
			sc.Step(`^Bob sees the pending approval restriction until Admin approves him$`, w.bobSeesPendingUntilApproved)
			sc.Step(`^Bob revisits Alice's invite link after approval$`, w.bobRevisitsInviteAfterApproval)
			sc.Step(`^Bob lands directly on Alice's wish list$`, w.bobLandsOnAliceList)

			sc.Step(`^Alice owns a wish list with item "([^"]*)"$`, w.aliceOwnsListWithItem)
			sc.Step(`^Bob and Carol both view Alice's wish list$`, func() error { return w.actorsViewAliceList("Bob", "Carol") })
			sc.Step(`^Bob claims "([^"]*)"$`, func(title string) error { return w.actorClaimsItem("Bob", title) })
			sc.Step(`^"([^"]*)" moves to Bob's "Gifts I've Claimed" drawer$`, func(title string) error { return w.itemMovesToClaimedDrawer(title, "Bob") })
			sc.Step(`^Alice refreshes her list and sees no claim status or shopper identity$`, w.aliceRefreshesAndSeesNoClaims)
			sc.Step(`^Carol clicks Claim this gift on her stale "([^"]*)" card$`, func(title string) error { return w.actorClaimsItem("Carol", title) })
			sc.Step(`^Carol sees the toast "([^"]*)" and the card disappears$`, func(toast string) error { return w.carolSeesToastAndCardDisappears(toast, "Espresso Machine") })

			sc.Step(`^Alice owns a wish list with item "([^"]*)" with notes "([^"]*)"$`, w.aliceOwnsListWithItemNotes)
			sc.Step(`^Bob has claimed "([^"]*)"$`, w.bobHasClaimedItem)
			sc.Step(`^Alice edits the notes of "([^"]*)" inline to "([^"]*)"$`, w.aliceEditsNotesInline)
			sc.Step(`^Bob refreshes Alice's wish list$`, func() error { return w.actorRefreshesAliceList("Bob") })
			sc.Step(`^Bob sees the "([^"]*)" badge on "([^"]*)"$`, w.bobSeesBadgeOnItem)
			sc.Step(`^Alice removes "([^"]*)" from her list$`, w.aliceRemovesItem)
			sc.Step(`^Bob unclaims "([^"]*)"$`, w.bobUnclaimsItem)
			sc.Step(`^"([^"]*)" is hidden from both Bob and Alice$`, w.itemHiddenFromBoth)

			sc.Step(`^Alice owns a wish list with high-priority "([^"]*)" and normal "([^"]*)"$`, w.aliceOwnsListWithPriorityItems)
			sc.Step(`^Alice toggles the priority star on "([^"]*)"$`, w.aliceTogglesPriorityStar)
			sc.Step(`^"([^"]*)" shows a filled priority star on Alice's list$`, w.itemShowsFilledPriorityStar)
			sc.Step(`^Bob views Alice's wish list$`, func() error { return w.actorsViewAliceList("Bob") })
			sc.Step(`^Bob opens Shopping and claims "([^"]*)" into Gifts I have claimed$`, w.bobOpensShoppingAndClaimsIntoClaimed)
			sc.Step(`^Bob marks "([^"]*)" as Bought and then Wrapped on Shopping$`, w.bobMarksBoughtAndWrappedInShopping)
			sc.Step(`^Bob collapses Alice in All Shared Lists and refreshes Shopping$`, w.bobCollapsesAliceAndRefreshes)
			sc.Step(`^Alice remains collapsed in All Shared Lists$`, w.aliceRemainsCollapsed)
			sc.Step(`^Alice changes her website theme to "festive" via the settings gear, revokes Bob's access, disables and re-enables invites$`, w.aliceChangesThemeGearRevokesAndTogglesInvites)
			sc.Step(`^Bob sees "This link is expired, ask for a new one" when clicking the revoked invite link$`, w.bobSeesExpiredInviteLink)
			sc.Step(`^Bob sees "Access revoked" on "([^"]*)" in Shopping while "([^"]*)" is released$`, w.bobSeesAccessRevokedAndReleased)
			sc.Step(`^Alice regenerates the invite link$`, w.aliceRegeneratesInviteLink)
			sc.Step(`^Bob can rejoin using Alice's new invite link$`, w.bobRejoinsUsingNewInviteLink)
			sc.Step(`^Alice creates a new private recipient list "([^"]*)"$`, w.aliceCreatesPrivateRecipientList)
			sc.Step(`^"([^"]*)" is created as private without claim indicators$`, w.listCreatedPrivateWithoutClaims)

		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"features"},
			TestingT: t,
		},
	}

	if suite.Run() != 0 {
		t.Fatal("non-zero status returned, failed to run feature tests")
	}
}
