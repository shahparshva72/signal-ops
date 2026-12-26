package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

func slugBase(name string) string {
	value := strings.ToLower(name)
	value = nonSlugChars.ReplaceAllString(value, "-")
	value = strings.Trim(value, "-")
	runes := []rune(value)
	if len(runes) > 40 {
		value = string(runes[:40])
	}
	value = strings.Trim(value, "-")
	if value == "" {
		return "workspace"
	}
	return value
}

func slugCandidates(base, creatorID string) []string {
	candidates := []string{base}
	for n := 2; n <= 10; n++ {
		candidates = append(candidates, base+"-"+strconv.Itoa(n))
	}
	for n := 11; n <= 200; n++ {
		sum := sha256.Sum256([]byte(creatorID + ":" + strconv.Itoa(n)))
		candidates = append(candidates, base+"-"+hex.EncodeToString(sum[:])[:8])
	}
	return candidates
}
