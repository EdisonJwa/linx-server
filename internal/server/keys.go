package server

import (
	"crypto/subtle"
	"fmt"
)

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

// minUserKeyLength is the shortest delete key or access password a client may
// choose. A generated delete key is longer. An empty delete key is not short:
// the server fills one in.
const minUserKeyLength = 8

func validateUserKeys(deleteKey, accessKey string) error {
	if userKeyTooShort(deleteKey) || userKeyTooShort(accessKey) {
		return fmt.Errorf("the delete key and the access key must be at least %d characters", minUserKeyLength)
	}
	return nil
}

func userKeyTooShort(key string) bool {
	return key != "" && len([]rune(key)) < minUserKeyLength
}
