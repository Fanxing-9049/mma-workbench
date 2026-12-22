package userdata

// LibAllowed reports whether a library name is permitted by the access set.
func LibAllowed(allowed map[string]bool, name string) bool {
	if allowed == nil {
		return true
	}
	return allowed[name]
}
