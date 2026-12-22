package access

import (
	"reflect"
	"testing"

	"mma/internal/config"
	"mma/internal/rbac"
)

func TestAllowedForUserAndFilters(t *testing.T) {
	d := Deps{
		Granted: func(uid string, play bool) map[string]bool {
			if play {
				return map[string]bool{"p1": true}
			}
			return map[string]bool{"p1": true, "p2": true}
		},
		LibraryRefs: func() []Ref {
			return []Ref{{PublicID: "p1", Name: "A", Enabled: true}, {PublicID: "p2", Name: "B", Enabled: false}, {PublicID: "p3", Name: "C", Enabled: true}}
		},
		Libraries: func() []config.Library {
			return []config.Library{{Name: "A"}, {Name: "B"}, {Name: "C"}}
		},
	}
	a := New(d)
	admin := &rbac.User{ID: "1", IsAdmin: true}
	if a.AllowedForUser(admin, false) != nil {
		t.Fatal("admin must get nil (all)")
	}
	if !a.CanView(admin, "C") || !a.CanPlay(admin, "C") {
		t.Fatal("admin can view/play anything")
	}
	u := &rbac.User{ID: "7"}
	if got := a.AllowedForUser(u, false); !reflect.DeepEqual(got, map[string]bool{"A": true}) {
		t.Fatalf("view allowed = %#v", got)
	}
	if got := a.AllowedForUser(u, true); !reflect.DeepEqual(got, map[string]bool{"A": true}) {
		t.Fatalf("play allowed = %#v", got)
	}
	if !a.CanView(u, "A") || a.CanView(u, "B") || a.CanView(u, "") {
		t.Fatal("CanView mismatch")
	}
	if got := a.AccessibleNames(u); !reflect.DeepEqual(got, []string{"A"}) {
		t.Fatalf("names = %#v", got)
	}
	if got := a.AccessibleNames(admin); !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		t.Fatalf("admin names = %#v", got)
	}
	if got := a.FilteredLibraries(u); len(got) != 1 || got[0].Name != "A" {
		t.Fatalf("filtered = %#v", got)
	}
	if got := a.FilteredLibraries(admin); len(got) != 3 {
		t.Fatalf("admin filtered = %#v", got)
	}
	// nil granted (missing auth store) means no access.
	empty := New(Deps{Granted: func(string, bool) map[string]bool { return nil }, LibraryRefs: d.LibraryRefs, Libraries: d.Libraries})
	if got := empty.AllowedForUser(u, false); len(got) != 0 {
		t.Fatalf("nil grants = %#v", got)
	}
}

func TestAppendLibFilter(t *testing.T) {
	w, args := AppendLibFilter([]string{"i.deleted_at=0"}, nil, "l.name", nil)
	if len(w) != 1 || len(args) != 0 {
		t.Fatalf("nil allowed changed query: %#v %#v", w, args)
	}
	w, args = AppendLibFilter([]string{"x"}, nil, "l.name", map[string]bool{})
	if len(w) != 2 || w[1] != "1=0" {
		t.Fatalf("empty allowed = %#v", w)
	}
	w, args = AppendLibFilter([]string{"x"}, []any{1}, "l.name", map[string]bool{"B": true, "A": true})
	if len(w) != 2 || w[1] != "l.name in (?,?)" || !reflect.DeepEqual(args, []any{1, "A", "B"}) {
		t.Fatalf("filter = %#v %#v", w, args)
	}
}
