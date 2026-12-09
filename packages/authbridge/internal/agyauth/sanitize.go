package agyauth

import (
	"errors"
	"strings"
)

func SanitizeCode(s string) (string, error) {
	code := strings.Trim(s, " \t")
	if code == "" {
		return "", errors.New("agyauth: authorization code is empty")
	}
	if len(code) > maxCodeLen {
		return "", errors.New("agyauth: authorization code is too long")
	}
	for i := range len(code) {
		if c := code[i]; c < 0x20 || c == 0x7f {
			return "", errors.New("agyauth: authorization code contains a control character")
		}
	}
	return code, nil
}
