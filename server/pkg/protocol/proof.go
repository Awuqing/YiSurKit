package protocol

import "encoding/base64"

func Encode(b []byte) string          { return base64.RawURLEncoding.EncodeToString(b) }
func Decode(s string) ([]byte, error) { return base64.RawURLEncoding.Strict().DecodeString(s) }
