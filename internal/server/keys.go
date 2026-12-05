package server

import "crypto/subtle"

// keysMatch compares a presented deletion key or access password with the one
// stored for a file, without letting the time the comparison takes tell how
// much of it was right. An empty presented key never matches: a file is only
// overwritten, deleted or opened by someone who holds its key.
func keysMatch(presented, stored string) bool {
	if presented == "" || stored == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(stored)) == 1
}
