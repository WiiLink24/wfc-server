// Modified from github.com/zdebeer99/goexpression
package filter

import (
	"strings"
	"unicode"
)

const charValidString string = "_"

// isSpace reports whether r is a space character.
func IsSpace(r rune) bool {
	return r == ' ' || r == '\t'
}

func IsNumber(r rune) bool {
	if r >= '0' && r <= '9' {
		return true
	}
	return r == '.' || (r >= 0x80 && unicode.IsDigit(r))
}

// isAlphaNumeric reports whether r is an alphabetic, digit, or underscore.
func IsAlphaNumeric(r rune) bool {
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
		return true
	}
	return r >= 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func IsQoute(r rune) bool {
	return strings.ContainsRune("\"'", r)
}

func HasChar(r rune, accept string) bool {
	return strings.ContainsRune(accept, r)
}

func (s *Scanner) Scan(valid func(r rune) bool) bool {
	var isvalid bool
	for valid(s.Next()) {
		isvalid = true
	}
	s.Backup()
	return isvalid
}

// scan upto to the end of a word, returns true if a word was scanned.
// a word must start with a letter or '_' and can contain numbers after the first character.
func (s *Scanner) ScanWord() bool {
	r := s.Next()
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (r >= 0x80 && unicode.IsLetter(r)) {
		for {
			r = s.Next()
			if IsAlphaNumeric(r) {
				continue
			} else {
				s.Backup()
				return true
			}
		}
	}
	s.Backup()
	return false
}

func (s *Scanner) ScanNumber() bool {
	state := s.SaveState()
	r := s.Next()
	isdigit := (r >= '0' && r <= '9') || (r >= 0x80 && unicode.IsDigit(r))
	if !isdigit && (r == '-' || r == '.') {
		//if the first char is '-' or '.' the next char must be a digit.
		nr := s.Next()
		if !((nr >= '0' && nr <= '9') || (nr >= 0x80 && unicode.IsDigit(nr))) {
			s.LoadState(state)
			return false
		} else {
			isdigit = true
		}
	} else if !isdigit {
		s.Backup()
		return false
	}
	if s.Scan(IsNumber) || isdigit {
		return true
	} else {
		s.LoadState(state)
		return false
	}
}
