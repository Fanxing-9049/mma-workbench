package access

import (
	"sort"
	"strings"

	"mma/internal/config"
	"mma/internal/rbac"
)

// Ref is the catalog-side library row used for ACL joins.
type Ref struct {
	PublicID string
	Name     string
	Enabled  bool
}

// Deps wires the ACL layer to server storage.
type Deps struct {
	// Granted returns the library public_ids a user may access in the given
	// column (can_view / can_play).
	Granted     func(userID string, play bool) map[string]bool
	LibraryRefs func() []Ref
	Libraries   func() []config.Library
}

// Service resolves per-user library access from the durable state database.
type Service struct {
	d Deps
}

// New builds an access service.
func New(d Deps) *Service { return &Service{d: d} }

// AllowedForUser returns the library names a user may access. nil means all
// libraries (owner/admin or auth disabled); an empty map means none.
func (a *Service) AllowedForUser(u *rbac.User, play bool) map[string]bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return nil
	}
	granted := a.d.Granted(u.ID, play)
	if granted == nil {
		return map[string]bool{}
	}
	out := map[string]bool{}
	for _, ref := range a.d.LibraryRefs() {
		if ref.Enabled && granted[ref.PublicID] {
			out[ref.Name] = true
		}
	}
	return out
}

// CanView reports whether u may view lib.
func (a *Service) CanView(u *rbac.User, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := a.AllowedForUser(u, false)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

// CanPlay reports whether u may play lib.
func (a *Service) CanPlay(u *rbac.User, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := a.AllowedForUser(u, true)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

// AccessibleNames lists the library names u may view, sorted.
func (a *Service) AccessibleNames(u *rbac.User) []string {
	if u == nil || u.IsAdmin || u.IsOwner {
		libs := a.d.Libraries()
		out := make([]string, 0, len(libs))
		for _, l := range libs {
			out = append(out, l.Name)
		}
		return out
	}
	allowed := a.AllowedForUser(u, false)
	out := make([]string, 0, len(allowed))
	for name := range allowed {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// FilteredLibraries returns the libraries visible to u.
func (a *Service) FilteredLibraries(u *rbac.User) []config.Library {
	all := a.d.Libraries()
	if u == nil || u.IsAdmin || u.IsOwner {
		return all
	}
	allowed := a.AllowedForUser(u, false)
	out := make([]config.Library, 0, len(all))
	for _, l := range all {
		if allowed[l.Name] {
			out = append(out, l)
		}
	}
	return out
}

// AppendLibFilter appends an ACL filter on library name to a query.
// nil means "all libraries" (owner/admin or auth disabled); an empty map means
// "no libraries".
func AppendLibFilter(where []string, args []any, col string, allowed map[string]bool) ([]string, []any) {
	if allowed == nil {
		return where, args
	}
	if len(allowed) == 0 {
		return append(where, "1=0"), args
	}
	names := make([]string, 0, len(allowed))
	for n := range allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	ph := make([]string, len(names))
	for i, n := range names {
		ph[i] = "?"
		args = append(args, n)
	}
	where = append(where, col+" in ("+strings.Join(ph, ",")+")")
	return where, args
}
