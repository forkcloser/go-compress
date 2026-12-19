package tarcmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"
)

// lettered are the characters GNU tar writes as a backslash and a letter,
// and letters the letter of each.
const (
	lettered = "\a\b\f\n\r\t\v\\"
	letters  = `abfnrtv\`
)

// quote is name as GNU tar prints one, in its "escape" style: a backslash
// doubled, a control character as C writes it, and in octal every byte that
// is no printable character. wide reads the bytes above ASCII as UTF-8;
// without it none of them prints.
func quote(name string, wide bool) string {
	plain := 0
	for plain < len(name) && name[plain] >= ' ' && name[plain] < 0x7f && name[plain] != '\\' {
		plain++
	}

	if plain == len(name) {
		return name
	}

	var out strings.Builder

	out.WriteString(name[:plain])

	for i := plain; i < len(name); {
		first, size := name[i], 1

		switch letter := strings.IndexByte(lettered, first); {
		case letter >= 0:
			out.WriteByte('\\')
			out.WriteByte(letters[letter])
		case first >= ' ' && first < 0x7f:
			out.WriteByte(first)
		default:
			var char rune

			char, size = utf8.DecodeRuneInString(name[i:])
			if wide && prints(char, size) {
				out.WriteString(name[i : i+size])

				break
			}

			// A character that does not print is escaped whole, byte by byte.
			for _, octet := range []byte(name[i : i+size]) {
				out.Write([]byte{'\\', '0' + octet>>6, '0' + octet>>3&7, '0' + octet&7})
			}
		}

		i += size
	}

	return out.String()
}

// prints reports whether the character decoded, of that many bytes, is one
// the C library of GNU tar prints in a UTF-8 locale: every character
// Unicode names but the controls and the line and paragraph separators.
func prints(char rune, size int) bool {
	if char == utf8.RuneError && size == 1 {
		return false
	}

	return unicode.In(char, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Zs, unicode.Cf, unicode.Co)
}

// utf8Locale reports whether the environment names UTF-8 as the encoding of
// characters, as the C library reads it: the first that is set of LC_ALL,
// LC_CTYPE and LANG decides, by the encoding after its "." or by being that
// encoding's name alone. With none set the encoding is the C locale's,
// ASCII, but on Windows, where these variables are no convention.
func utf8Locale() bool {
	for _, variable := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		encoding := os.Getenv(variable)
		if encoding == "" {
			continue
		}

		if _, after, found := strings.Cut(encoding, "."); found {
			encoding = after
		}

		encoding, _, _ = strings.Cut(encoding, "@")

		return strings.EqualFold(encoding, "UTF-8") || strings.EqualFold(encoding, "UTF8")
	}

	return runtime.GOOS == "windows"
}

// unquote is a name tar is given, read as GNU tar reads one: after a
// backslash, the letter C gives a character, a "?" for DEL, or up to three
// octal digits, are that character, a second backslash is one, and before
// anything else the backslash stays.
func unquote(name string) string {
	if !strings.Contains(name, `\`) {
		return name
	}

	out := make([]byte, 0, len(name))

	for i := 0; i < len(name); i++ {
		if name[i] != '\\' || i+1 == len(name) {
			out = append(out, name[i])

			continue
		}

		i++

		switch letter := strings.IndexByte(letters, name[i]); {
		case letter >= 0:
			out = append(out, lettered[letter])
		case name[i] == '?':
			out = append(out, '\x7f')
		case octal(name[i]):
			var value byte

			for end := i + 3; i < end && i < len(name) && octal(name[i]); i++ {
				value = value<<3 + name[i] - '0'
			}

			out = append(out, value)
			i--
		default:
			out = append(out, '\\', name[i])
		}
	}

	return string(out)
}

func octal(digit byte) bool { return digit >= '0' && digit <= '7' }

// operand is the name of a file --create is given: unquoted, but where a
// backslash separates the elements of a path.
func operand(name string) string {
	if filepath.Separator == '\\' {
		return name
	}

	return unquote(name)
}
