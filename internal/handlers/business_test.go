package handlers_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/nexusknox/bookly/internal/models"
)

// signUpOwner registers a business owner and returns their client and user.
func signUpOwner(t *testing.T, a *app, email string) (*http.Client, *models.User) {
	t.Helper()
	c := a.client(t)
	expectRedirect(t, post(t, c, a.server.URL+"/register", registerForm(email, "business_owner")), "/dashboard/business")
	u, err := a.store.GetByEmail(context.Background(), email)
	if err != nil {
		t.Fatal(err)
	}
	return c, u
}

func businessForm(name, category string) url.Values {
	return url.Values{
		"name":     {name},
		"category": {category},
		"email":    {"hello@example.com"},
		"phone":    {"+254 700 000 000"},
		"city":     {"Nairobi"},
		"country":  {"Kenya"},
		"timezone": {"Africa/Nairobi"},
		"currency": {"KES"},
	}
}

// createBusiness submits the business form and returns the new business.
func createBusiness(t *testing.T, a *app, c *http.Client, owner *models.User, name string) models.Business {
	t.Helper()
	resp := post(t, c, a.server.URL+"/dashboard/businesses", businessForm(name, "barbershop"))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create business: status %d: %s", resp.StatusCode, body(t, resp))
	}
	list, _ := a.store.Businesses().ListByOwner(context.Background(), owner.ID)
	for _, b := range list {
		if b.Name == name {
			if want := fmt.Sprintf("/dashboard/businesses/%d?notice=business-created", b.ID); resp.Header.Get("Location") != want {
				t.Errorf("Location = %q, want %q", resp.Header.Get("Location"), want)
			}
			return b
		}
	}
	t.Fatalf("business %q not stored", name)
	return models.Business{}
}

func serviceForm(name, price, duration string) url.Values {
	return url.Values{
		"name":                  {name},
		"description":           {"Classic cut"},
		"price":                 {price},
		"duration_minutes":      {duration},
		"buffer_before_minutes": {"5"},
		"buffer_after_minutes":  {"10"},
		"is_active":             {"true"},
	}
}

func multipartUpload(t *testing.T, field string, data []byte, extra map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range extra {
		w.WriteField(k, v)
	}
	if data != nil {
		fw, err := w.CreateFormFile(field, "upload.png")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(data)
	}
	w.Close()
	return &buf, w.FormDataContentType()
}

func upload(t *testing.T, c *http.Client, u, field string, data []byte, extra map[string]string) *http.Response {
	t.Helper()
	buf, ct := multipartUpload(t, field, data, extra)
	resp, err := c.Post(u, ct, buf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func pngData(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOwnerCreatesAndEditsBusiness(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")

	if got := get(t, c, a.server.URL+"/dashboard/businesses/new"); got.StatusCode != http.StatusOK {
		t.Fatalf("new form status %d", got.StatusCode)
	}
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	if b.Slug != "fresh-cuts" || b.Currency != "KES" || b.Status != models.BusinessActive {
		t.Errorf("stored business = %+v", b)
	}

	manage := body(t, get(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d?notice=business-created", b.ID)))
	if !strings.Contains(manage, "Fresh Cuts") || !strings.Contains(manage, "Your business has been created") {
		t.Error("management page missing business name or notice")
	}
	// Unknown notice keys are ignored rather than echoed.
	if strings.Contains(body(t, get(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d?notice=<b>pwned</b>", b.ID))), "pwned") {
		t.Error("arbitrary notice text was rendered")
	}

	dash := body(t, get(t, c, a.server.URL+"/dashboard/business"))
	if !strings.Contains(dash, fmt.Sprintf("/dashboard/businesses/%d", b.ID)) {
		t.Error("dashboard does not link to the business")
	}

	edit := get(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/edit", b.ID))
	if edit.StatusCode != http.StatusOK || !strings.Contains(body(t, edit), `value="Fresh Cuts"`) {
		t.Error("edit form not pre-filled")
	}
	form := businessForm("Fresh Cuts Downtown", "hair_salon")
	form.Set("website", "https://freshcuts.example")
	resp := post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/edit", b.ID), form)
	expectRedirect(t, resp, fmt.Sprintf("/dashboard/businesses/%d?notice=business-updated", b.ID))
	got, _ := a.store.Businesses().GetByID(context.Background(), b.ID)
	if got.Name != "Fresh Cuts Downtown" || got.Category != "hair_salon" || got.Slug != "fresh-cuts" {
		t.Errorf("after edit: %+v", got)
	}
}

func TestBusinessFormValidationErrors(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")

	form := businessForm("", "casino")
	form.Set("website", "javascript:alert(1)")
	resp := post(t, c, a.server.URL+"/dashboard/businesses", form)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d", resp.StatusCode)
	}
	html := body(t, resp)
	for _, msg := range []string{"Enter a business name", "Choose a category", "Enter a full web address"} {
		if !strings.Contains(html, msg) {
			t.Errorf("missing message %q", msg)
		}
	}
	if !strings.Contains(html, `value="javascript:alert(1)"`) {
		t.Error("submitted values should be kept in the form")
	}
	if list, _ := a.store.Businesses().ListByOwner(context.Background(), owner.ID); len(list) != 0 {
		t.Error("invalid business was stored")
	}

	b := createBusiness(t, a, c, owner, "Valid")
	bad := businessForm("Valid", "barbershop")
	bad.Set("timezone", "Mars/Base")
	resp = post(t, c, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/edit", b.ID), bad)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, resp), "valid time zone") {
		t.Errorf("edit validation: status %d", resp.StatusCode)
	}
}

func TestBusinessManagementRequiresOwnerRole(t *testing.T) {
	a := newApp(t)
	customer := a.client(t)
	post(t, customer, a.server.URL+"/register", registerForm("c@example.com", "customer"))
	anon := a.client(t)

	paths := []string{"/dashboard/businesses/new", "/dashboard/businesses/1", "/dashboard/businesses/1/edit", "/dashboard/businesses/1/services/new"}
	for _, p := range paths {
		if got := get(t, customer, a.server.URL+p).StatusCode; got != http.StatusForbidden {
			t.Errorf("customer GET %s: %d, want 403", p, got)
		}
		resp := get(t, anon, a.server.URL+p)
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
			t.Errorf("anonymous GET %s: %d %s", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	if got := post(t, customer, a.server.URL+"/dashboard/businesses", businessForm("Sneaky", "barbershop")).StatusCode; got != http.StatusForbidden {
		t.Errorf("customer create: %d", got)
	}
	if got := post(t, anon, a.server.URL+"/dashboard/businesses", businessForm("Sneaky", "barbershop")).StatusCode; got != http.StatusSeeOther {
		t.Errorf("anonymous create: %d", got)
	}
	if page, _, _ := a.store.Businesses().SearchActive(context.Background(), models.BusinessFilter{Limit: 10}); len(page) != 0 {
		t.Error("business created without owner role")
	}
}

func TestOwnersCannotManageOtherOwnersBusinesses(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	alice, aliceUser := signUpOwner(t, a, "alice@example.com")
	bob, bobUser := signUpOwner(t, a, "bob@example.com")

	aliceBiz := createBusiness(t, a, alice, aliceUser, "Alice Cuts")
	bobBiz := createBusiness(t, a, bob, bobUser, "Bob Cuts")
	expectRedirect(t, post(t, alice, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/services", aliceBiz.ID),
		serviceForm("Haircut", "20", "30")), fmt.Sprintf("/dashboard/businesses/%d?notice=service-created", aliceBiz.ID))
	expectRedirect(t, upload(t, alice, a.server.URL+fmt.Sprintf("/dashboard/businesses/%d/images", aliceBiz.ID), "image", pngData(t), nil),
		fmt.Sprintf("/dashboard/businesses/%d?notice=image-added", aliceBiz.ID))
	aliceSvc, _ := a.store.Services().ListByBusiness(ctx, aliceBiz.ID, false)
	aliceImg, _ := a.store.Images().ListByBusiness(ctx, aliceBiz.ID)

	base := fmt.Sprintf("%s/dashboard/businesses/%d", a.server.URL, aliceBiz.ID)
	svcPath := fmt.Sprintf("%s/services/%d", base, aliceSvc[0].ID)
	// Bob's own business ID combined with Alice's service ID.
	crossSvcPath := fmt.Sprintf("%s/dashboard/businesses/%d/services/%d", a.server.URL, bobBiz.ID, aliceSvc[0].ID)

	gets := []string{base, base + "/edit", base + "/services/new", svcPath + "/edit", crossSvcPath + "/edit"}
	for _, u := range gets {
		if got := get(t, bob, u).StatusCode; got != http.StatusNotFound {
			t.Errorf("bob GET %s: %d, want 404", strings.TrimPrefix(u, a.server.URL), got)
		}
	}
	posts := map[string]url.Values{
		base + "/edit":           businessForm("Hijacked", "barbershop"),
		base + "/status":         {"active": {"false"}},
		base + "/logo/delete":    nil,
		base + "/services":       serviceForm("Injected", "1", "30"),
		svcPath + "/edit":        serviceForm("Hijacked", "1", "30"),
		svcPath + "/status":      {"active": {"false"}},
		svcPath + "/delete":      nil,
		crossSvcPath + "/edit":   serviceForm("Hijacked", "1", "30"),
		crossSvcPath + "/delete": nil,
		fmt.Sprintf("%s/images/%d/delete", base, aliceImg[0].ID):                                            nil,
		fmt.Sprintf("%s/dashboard/businesses/%d/images/%d/delete", a.server.URL, bobBiz.ID, aliceImg[0].ID): nil,
	}
	for u, form := range posts {
		if got := post(t, bob, u, form).StatusCode; got != http.StatusNotFound {
			t.Errorf("bob POST %s: %d, want 404", strings.TrimPrefix(u, a.server.URL), got)
		}
	}
	for _, u := range []string{base + "/logo", base + "/images"} {
		if got := upload(t, bob, u, "logo", pngData(t), nil).StatusCode; got != http.StatusNotFound {
			t.Errorf("bob upload %s: %d, want 404", strings.TrimPrefix(u, a.server.URL), got)
		}
	}

	got, _ := a.store.Businesses().GetByID(ctx, aliceBiz.ID)
	if got.Name != "Alice Cuts" || got.Status != models.BusinessActive || got.LogoFilename != "" {
		t.Errorf("alice's business was modified: %+v", got)
	}
	svcs, _ := a.store.Services().ListByBusiness(ctx, aliceBiz.ID, true)
	if len(svcs) != 1 || svcs[0].Name != "Haircut" {
		t.Errorf("alice's services were modified: %+v", svcs)
	}
	if imgs, _ := a.store.Images().ListByBusiness(ctx, aliceBiz.ID); len(imgs) != 1 {
		t.Error("alice's image was deleted")
	}
	if bobSvcs, _ := a.store.Services().ListByBusiness(ctx, bobBiz.ID, false); len(bobSvcs) != 0 {
		t.Error("service leaked into bob's business")
	}

	// Bob's dashboard never shows Alice's business.
	if strings.Contains(body(t, get(t, bob, a.server.URL+"/dashboard/business")), "Alice Cuts") {
		t.Error("bob's dashboard lists alice's business")
	}
}

func TestMalformedIDsAreNotFound(t *testing.T) {
	a := newApp(t)
	c, _ := signUpOwner(t, a, "owner@example.com")
	for _, p := range []string{"/dashboard/businesses/abc", "/dashboard/businesses/0", "/dashboard/businesses/-1/edit",
		"/dashboard/businesses/999/services/xyz/edit", "/dashboard/businesses/99999999999999999999"} {
		if got := get(t, c, a.server.URL+p).StatusCode; got != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, got)
		}
	}
}

func TestBusinessActivateDeactivate(t *testing.T) {
	a := newApp(t)
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	statusURL := fmt.Sprintf("%s/dashboard/businesses/%d/status", a.server.URL, b.ID)

	expectRedirect(t, post(t, c, statusURL, url.Values{"active": {"false"}}),
		fmt.Sprintf("/dashboard/businesses/%d?notice=business-deactivated", b.ID))
	if get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts").StatusCode != http.StatusNotFound {
		t.Error("inactive business profile should be hidden")
	}
	if strings.Contains(body(t, get(t, a.client(t), a.server.URL+"/businesses")), "Fresh Cuts") {
		t.Error("inactive business listed in directory")
	}

	expectRedirect(t, post(t, c, statusURL, url.Values{"active": {"true"}}),
		fmt.Sprintf("/dashboard/businesses/%d?notice=business-activated", b.ID))
	if get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts").StatusCode != http.StatusOK {
		t.Error("reactivated business profile should be visible")
	}

	suspended := a.store.Businesses().Add(models.Business{OwnerID: owner.ID, Name: "Banned", Slug: "banned", Status: models.BusinessSuspended})
	resp := post(t, c, fmt.Sprintf("%s/dashboard/businesses/%d/status", a.server.URL, suspended.ID), url.Values{"active": {"true"}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body(t, resp), "suspended by an administrator") {
		t.Errorf("suspended reactivation: %d", resp.StatusCode)
	}
}

func TestServiceManagementFlow(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	base := fmt.Sprintf("%s/dashboard/businesses/%d", a.server.URL, b.ID)

	if get(t, c, base+"/services/new").StatusCode != http.StatusOK {
		t.Fatal("new service form")
	}
	bad := post(t, c, base+"/services", serviceForm("", "abc", "2"))
	if bad.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid service status %d", bad.StatusCode)
	}
	html := body(t, bad)
	for _, msg := range []string{"Enter a service name", "Enter a price", "Duration must be between"} {
		if !strings.Contains(html, msg) {
			t.Errorf("missing message %q", msg)
		}
	}

	expectRedirect(t, post(t, c, base+"/services", serviceForm("Haircut", "1500", "45")),
		fmt.Sprintf("/dashboard/businesses/%d?notice=service-created", b.ID))
	list, _ := a.store.Services().ListByBusiness(ctx, b.ID, false)
	if len(list) != 1 || list[0].PriceCents != 150000 || list[0].DurationMinutes != 45 || list[0].BufferAfterMinutes != 10 {
		t.Fatalf("stored services: %+v", list)
	}
	svc := list[0]
	svcURL := fmt.Sprintf("%s/services/%d", base, svc.ID)

	manage := body(t, get(t, c, base))
	if !strings.Contains(manage, "KES 1,500.00") || !strings.Contains(manage, "45 min") {
		t.Error("management page does not show price and duration")
	}

	dup := post(t, c, base+"/services", serviceForm("HAIRCUT", "10", "30"))
	if dup.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, dup), "already offer a service") {
		t.Errorf("duplicate service: %d", dup.StatusCode)
	}

	editForm := body(t, get(t, c, svcURL+"/edit"))
	if !strings.Contains(editForm, `value="1500.00"`) {
		t.Error("edit form not pre-filled with price")
	}
	expectRedirect(t, post(t, c, svcURL+"/edit", serviceForm("Haircut & beard", "2000", "60")),
		fmt.Sprintf("/dashboard/businesses/%d?notice=service-updated", b.ID))

	profile := body(t, get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts"))
	if !strings.Contains(profile, "Haircut &amp; beard") || !strings.Contains(profile, "KES 2,000.00") || !strings.Contains(profile, "1 h") {
		t.Error("public profile does not show the service")
	}

	expectRedirect(t, post(t, c, svcURL+"/status", url.Values{"active": {"false"}}),
		fmt.Sprintf("/dashboard/businesses/%d?notice=service-deactivated", b.ID))
	if strings.Contains(body(t, get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts")), "Haircut &amp; beard") {
		t.Error("deactivated service still shown publicly")
	}
	if !strings.Contains(body(t, get(t, c, base)), "Haircut &amp; beard") {
		t.Error("deactivated service should still be listed for the owner")
	}

	expectRedirect(t, post(t, c, svcURL+"/delete", nil),
		fmt.Sprintf("/dashboard/businesses/%d?notice=service-deleted", b.ID))
	if all, _ := a.store.Services().ListByBusiness(ctx, b.ID, false); len(all) != 0 {
		t.Error("service not deleted")
	}
	if get(t, c, svcURL+"/edit").StatusCode != http.StatusNotFound {
		t.Error("deleted service edit form should be 404")
	}
}

func TestLogoAndGalleryUploads(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	c, owner := signUpOwner(t, a, "owner@example.com")
	b := createBusiness(t, a, c, owner, "Fresh Cuts")
	base := fmt.Sprintf("%s/dashboard/businesses/%d", a.server.URL, b.ID)

	expectRedirect(t, upload(t, c, base+"/logo", "logo", pngData(t), nil),
		fmt.Sprintf("/dashboard/businesses/%d?notice=logo-updated", b.ID))
	got, _ := a.store.Businesses().GetByID(ctx, b.ID)
	if got.LogoFilename == "" {
		t.Fatal("logo not stored")
	}
	img := get(t, a.client(t), a.server.URL+"/uploads/"+got.LogoFilename)
	if img.StatusCode != http.StatusOK || img.Header.Get("Content-Type") != "image/png" || img.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("serving logo: %d %v", img.StatusCode, img.Header)
	}
	if !strings.Contains(body(t, get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts")), "/uploads/"+got.LogoFilename) {
		t.Error("public profile does not show the logo")
	}

	// Rejected uploads re-render the page with an explanation.
	bad := upload(t, c, base+"/logo", "logo", []byte("<svg onload=alert(1)></svg>"), nil)
	if bad.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, bad), "Upload a JPEG, PNG or WebP image") {
		t.Errorf("svg logo: %d", bad.StatusCode)
	}
	missing := upload(t, c, base+"/logo", "logo", nil, nil)
	if missing.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body(t, missing), "Choose an image") {
		t.Errorf("missing file: %d", missing.StatusCode)
	}
	huge := upload(t, c, base+"/images", "image", bytes.Repeat([]byte{0x89}, testMaxUpload*2), nil)
	if huge.StatusCode != http.StatusRequestEntityTooLarge || !strings.Contains(body(t, huge), "too large") {
		t.Errorf("oversized upload: %d", huge.StatusCode)
	}

	expectRedirect(t, upload(t, c, base+"/images", "image", pngData(t), map[string]string{"caption": "Our chairs"}),
		fmt.Sprintf("/dashboard/businesses/%d?notice=image-added", b.ID))
	images, _ := a.store.Images().ListByBusiness(ctx, b.ID)
	if len(images) != 1 || images[0].Caption != "Our chairs" {
		t.Fatalf("gallery: %+v", images)
	}
	if !strings.Contains(body(t, get(t, a.client(t), a.server.URL+"/businesses/fresh-cuts")), "Our chairs") {
		t.Error("public profile does not show the gallery")
	}

	expectRedirect(t, post(t, c, fmt.Sprintf("%s/images/%d/delete", base, images[0].ID), nil),
		fmt.Sprintf("/dashboard/businesses/%d?notice=image-deleted", b.ID))
	if get(t, a.client(t), a.server.URL+"/uploads/"+images[0].Filename).StatusCode != http.StatusNotFound {
		t.Error("deleted image is still served")
	}

	expectRedirect(t, post(t, c, base+"/logo/delete", nil), fmt.Sprintf("/dashboard/businesses/%d?notice=logo-removed", b.ID))
	if get(t, a.client(t), a.server.URL+"/uploads/"+got.LogoFilename).StatusCode != http.StatusNotFound {
		t.Error("removed logo is still served")
	}
}
