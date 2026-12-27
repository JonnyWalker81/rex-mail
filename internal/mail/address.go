package mail

import (
	"errors"
	"mime"
	netmail "net/mail"
	"strconv"
	"strings"
	"unicode"

	"github.com/emersion/go-message/charset"
)

var addressParser = netmail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader}}

// ParseAddresses reads a comma-separated list of addresses as a person or a
// header writes one, and checks each with CheckEmail. An empty list is nil.
func ParseAddresses(list string) ([]Address, error) {
	list = strings.TrimRight(strings.TrimSpace(list), ", \t")
	if list == "" {
		return nil, nil
	}
	out, err := ReadAddressHeader(list)
	if err != nil {
		return nil, errors.New("not a list of addresses, such as Ada <ada@example.org>, bob@example.org")
	}
	for _, a := range out {
		if err := CheckEmail(a.Email); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// FormatAddress writes a as ParseAddresses reads it, with its name in UTF-8.
func FormatAddress(a Address) string {
	if a.Name == "" {
		return a.Email
	}
	name := a.Name
	// An encoded word outside quotes would be decoded on the way back.
	if strings.ContainsAny(name, `()<>[]:;@\,."`) || strings.Contains(name, "=?") || strings.TrimSpace(name) != name {
		name = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
	}
	return name + " <" + a.Email + ">"
}

// CheckEmail reports why email is not an address that mail can be sent to. It
// accepts the plain form, local@domain in ASCII, and none of the quoted or
// bracketed forms that could smuggle a second address into a command.
func CheckEmail(email string) error {
	bad := errors.New("not an email address: " + strconv.QuoteToASCII(email))
	local, domain, ok := strings.Cut(email, "@")
	if !ok || len(email) > 254 || !dotted(local, "!#$%&'*+-/=?^_`{|}~") || !dotted(domain, "-_") {
		return bad
	}
	return nil
}

// dotted reports whether s is runs of ASCII letters, digits and extra, joined by
// single dots.
func dotted(s, extra string) bool {
	for part := range strings.SplitSeq(s, ".") {
		if part == "" || strings.ContainsFunc(part, func(r rune) bool {
			return r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(extra, r)
		}) {
			return false
		}
	}
	return true
}

// ReadAddressHeader reads the value of an address header, encoded words and all,
// without checking the addresses.
func ReadAddressHeader(value string) ([]Address, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	parsed, err := addressParser.ParseList(value)
	if err != nil {
		return nil, err
	}
	out := make([]Address, len(parsed))
	for i, a := range parsed {
		out[i] = Address{Name: a.Name, Email: a.Address}
	}
	return out, nil
}
