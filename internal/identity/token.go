package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

func RandomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func Digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
