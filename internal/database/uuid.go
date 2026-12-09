package database

import (
	"encoding/hex"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// ParseUserID binds the canonical account ID used by HTTP and OIDC to a UUID column.
// Invalid input binds as NULL and matches no UUID key.
func ParseUserID(value string) pgtype.UUID {
	var id pgtype.UUID
	if len(value) != hex.EncodedLen(len(id.Bytes)) || value != strings.ToLower(value) {
		return id
	}
	_, err := hex.Decode(id.Bytes[:], []byte(value))
	id.Valid = err == nil
	return id
}

// FormatUserID renders a UUID using the account ID format shared by HTTP and OIDC.
func FormatUserID(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return hex.EncodeToString(id.Bytes[:])
}
