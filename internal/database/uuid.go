package database

import (
	"encoding/hex"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// ParseID binds the compact UUID representation used by the portal to a UUID column.
// Invalid input binds as NULL and matches no UUID key.
func ParseID(value string) pgtype.UUID {
	var id pgtype.UUID
	if len(value) != hex.EncodedLen(len(id.Bytes)) || value != strings.ToLower(value) {
		return id
	}
	_, err := hex.Decode(id.Bytes[:], []byte(value))
	id.Valid = err == nil
	return id
}

// FormatID renders a UUID as lowercase hexadecimal without hyphens.
func FormatID(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return hex.EncodeToString(id.Bytes[:])
}
