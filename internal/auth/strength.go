package auth

import (
	"slices"
	"strings"
	"unicode"
)

// The words people like most in passwords. Such lists are the first thing that
// attackers try, with digits and signs added.
var commonWords = strings.Fields(`
	password passwort passwd passphrase contrasena motdepasse senha haslo parola wachtwoord geheim secret
	admin administrator root user guest login welcome willkommen letmein changeme default master access
	test demo hello hallo iloveyou love lovely sunshine princess monkey dragon shadow freedom whatever
	superman batman pokemon starwars football fussball baseball soccer hockey computer internet server
	summer winter spring autumn sommer herbst january february march april june july august september
	october november december monday tuesday wednesday thursday friday saturday sunday
	michael jordan jessica charlie daniel thomas andrew ashley jennifer michelle robert
	google facebook apple samsung android windows trustno flower cookie cheese banana orange purple
	dailyrill reader feed news abc123 1q2w3e4r 1qaz2wsx zaq12wsx qazwsx
`)

var keyboardRows = []string{"1234567890", "qwertyuiop", "asdfghjkl", "zxcvbnm", "qwertzuiop", "yxcvbnm", "azertyuiop", "qsdfghjklm", "wxcvbn", "йцукенгшщзхъ", "фывапролджэ"}

// Signs that people use in place of letters.
var disguise = strings.NewReplacer("0", "o", "1", "i", "3", "e", "4", "a", "5", "s", "7", "t", "8", "b", "@", "a", "$", "s", "!", "i", "€", "e")

// effort says how many separate things someone has to guess. A character counts
// as one, but so does a whole common word, a year, a part of a keyboard row,
// and a repeated character. personal are words that tell something about the user.
func effort(password string, personal ...string) (n int) {
	plain := []rune(strings.ToLower(password))
	read := []rune(disguise.Replace(string(plain)))
	words := slices.Clone(commonWords)
	for _, p := range personal {
		words = append(words, strings.FieldsFunc(strings.ToLower(p), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })...)
	}
	for at := 0; at < len(plain); n++ {
		most := 1
		for _, w := range words {
			word := []rune(w)
			if len(word) > max(most, 2) && (hasPrefix(plain[at:], word) || hasPrefix(read[at:], word)) {
				most = len(word)
			}
		}
		at += max(most, patternLength(plain[at:]))
	}
	return n
}

func hasPrefix(s, prefix []rune) bool {
	return len(s) >= len(prefix) && slices.Equal(s[:len(prefix)], prefix)
}

// patternLength returns how many of the first characters follow from the one
// before, or 1.
func patternLength(s []rune) int {
	if len(s) >= 4 && (s[0] == '1' && s[1] == '9' || s[0] == '2' && s[1] == '0') && unicode.IsDigit(s[2]) && unicode.IsDigit(s[3]) {
		return 4 // a year
	}
	longest := 1
	for _, step := range []rune{0, 1, -1} { // aaaa, abcd, 4321
		n := 1
		for n < len(s) && s[n]-s[n-1] == step {
			n++
		}
		longest = max(longest, n)
	}
	for _, row := range keyboardRows {
		keys := []rune(row)
		for _, step := range []int{1, -1} {
			n := 1
			for i := slices.Index(keys, s[0]); i >= 0 && n < len(s) && i+n*step >= 0 && i+n*step < len(keys) && keys[i+n*step] == s[n]; {
				n++
			}
			longest = max(longest, n)
		}
	}
	if longest < 3 {
		return 1
	}
	return longest
}
