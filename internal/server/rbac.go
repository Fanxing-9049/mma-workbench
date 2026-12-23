package server

import (
	"context"
	"database/sql"
	"net/http"

	"mma/internal/rbac"
	"mma/internal/store"
)

const (
	bcryptCost = rbac.BcryptCost

	roleOwner = rbac.RoleOwner
	roleAdmin = rbac.RoleAdmin
	roleUser  = rbac.RoleUser

	permLibraryView    = rbac.PermLibraryView
	permLibraryPlay    = rbac.PermLibraryPlay
	permLibraryManage  = rbac.PermLibraryManage
	permLibraryScan    = rbac.PermLibraryScan
	permMetadataEdit   = rbac.PermMetadataEdit
	permUserManage     = rbac.PermUserManage
	permSystemSettings = rbac.PermSystemSettings
	permLogsView       = rbac.PermLogsView
	permEmbyAccess     = rbac.PermEmbyAccess

	sessionCookieName = authCookieName
	sessionTTL        = rbac.SessionTTL
)

var allPermissions = rbac.AllPermissions
var permissionDescriptions = rbac.PermissionDescriptions
var rolePermissions = rbac.RolePermissions

const rbacSchema = rbac.Schema

type authStore struct {
	db   *sql.DB
	path string
	err  error
}

// AuthUser is a resolved account with its effective permissions.
type AuthUser = rbac.User

type authUserCtxKey struct{}

func currentAuthUser(r *http.Request) *AuthUser {
	if r == nil {
		return nil
	}
	u, _ := r.Context().Value(authUserCtxKey{}).(*AuthUser)
	return u
}

func withAuthUser(r *http.Request, u *AuthUser) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), authUserCtxKey{}, u))
}

// hasPermission reports whether the authenticated request user may perform
// perm. Auth-disabled installs allow everything (single-user local mode).
func (s *Server) hasPermission(r *http.Request, perm string) bool {
	if perm == "" || !s.authEnabled() {
		return true
	}
	u := currentAuthUser(r)
	return u != nil && u.Can(perm)
}

func newOpaqueID() string { return rbac.NewID() }

// catalogDBPath is the rebuildable index database (items, media files, FTS).
func (s *Server) catalogDBPath() string {
	return store.ResolveCatalogPath(s.cfgSnap().DataDir, s.cfgSnap().CatalogDB)
}

// stateDBPath is the durable state database (users, sessions, audit, webhook
// delivery, library access). It is always a separate file from the catalog.
func (s *Server) stateDBPath() string {
	return store.ResolveStatePath(s.cfgSnap().DataDir, s.cfgSnap().StateDB, s.cfgSnap().CatalogDB)
}
