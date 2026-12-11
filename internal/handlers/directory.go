package handlers

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/nexusknox/bookly/internal/service"
)

// directoryView is the data of the directory page.
type directoryView struct {
	*service.DirectoryPage
	PrevURL string
	NextURL string
}

// directoryURL builds a directory link that keeps the current filters.
func directoryURL(q, category string, page int) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if category != "" {
		v.Set("category", category)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if len(v) == 0 {
		return "/businesses"
	}
	return "/businesses?" + v.Encode()
}

// BrowseBusinesses lists active businesses, with search, category filter and pages.
func (h *Handlers) BrowseBusinesses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	res, err := h.Directory.Search(r.Context(), service.DirectoryQuery{
		Query:    q.Get("q"),
		Category: q.Get("category"),
		Page:     page,
	})
	if err != nil {
		h.serverError(w, r, err)
		return
	}
	view := directoryView{DirectoryPage: res}
	if res.HasPrev() {
		view.PrevURL = directoryURL(res.Query, res.Category, res.PrevPage())
	}
	if res.HasNext() {
		view.NextURL = directoryURL(res.Query, res.Category, res.NextPage())
	}
	p := h.page(r, "Find a business")
	p.Data = view
	h.Renderer.Render(w, http.StatusOK, "directory", p)
}

// ShowBusiness shows the public page of an active business.
func (h *Handlers) ShowBusiness(w http.ResponseWriter, r *http.Request) {
	profile, err := h.Directory.Profile(r.Context(), r.PathValue("slug"))
	if err != nil {
		h.serviceError(w, r, err)
		return
	}
	p := h.page(r, profile.Business.Name)
	p.Data = profile
	h.Renderer.Render(w, http.StatusOK, "business_profile", p)
}
