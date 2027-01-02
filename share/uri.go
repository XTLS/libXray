package share

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

var errInvalidShareURI = errors.New("invalid share URI")

type userInfoRequirement uint8

const (
	userInfoOptional userInfoRequirement = iota
	userInfoRequireBoth
)

type parsedShareURI struct {
	Scheme   string
	URL      *url.URL
	Query    shareQuery
	Fragment string
}

type splitURIParts struct {
	scheme           string
	authorityAndPath string
	rawQuery         string
	fragment         string
}

// splitShareURIParts performs pre-parse splitting and userinfo sanitization:
// splits #fragment, validates scheme://, splits ?query, and escapes bare '/'
// inside userinfo before '@' so url.Parse never misinterprets Base64 keys.
func splitShareURIParts(raw string) (splitURIParts, bool) {
	mainPart, fragment := splitShareFragment(raw)
	scheme, rest, found := strings.Cut(mainPart, "://")
	if !found || scheme == "" {
		return splitURIParts{}, false
	}
	authorityAndPath, rawQuery, _ := strings.Cut(rest, "?")
	return splitURIParts{
		scheme:           strings.ToLower(scheme),
		authorityAndPath: escapeUserInfoSlash(authorityAndPath),
		rawQuery:         rawQuery,
		fragment:         fragment,
	}, true
}

// parseShareURI parses a share-link URI with tolerant handling for real-world
// subscriptions:
//   - splits and tolerantly decodes #fragment before url.Parse so unescaped %,
//     spaces, or brackets in remarks never discard valid nodes;
//   - splits ?query before url.Parse and parses pairs strictly on '&' (not ';')
//     and the first '=', matching RFC 3986 / v2rayN conventions;
//   - normalizes the scheme to lowercase;
//   - preserves '+' in userinfo and tolerates unescaped '%' in authority.
func parseShareURI(raw string) (*parsedShareURI, error) {
	parts, ok := splitShareURIParts(raw)
	if !ok {
		return nil, &url.Error{Op: "parse", URL: raw, Err: errInvalidShareURI}
	}
	parsed, err := parseBaseURLWithRetry(parts.scheme + "://" + parts.authorityAndPath)
	if err != nil {
		return nil, err
	}
	return newParsedShareURI(parts.scheme, parsed, parts.rawQuery, parts.fragment), nil
}

// parseShareURIHostPort parses raw with parseShareURI and validates a non-empty
// host and 1..65535 port.
func parseShareURIHostPort(raw string) (*parsedShareURI, string, uint16, error) {
	parsed, err := parseShareURI(raw)
	if err != nil {
		return nil, "", 0, err
	}
	host := parsed.URL.Hostname()
	if host == "" {
		return nil, "", 0, fmt.Errorf("missing %s host", parsed.Scheme)
	}
	port, err := parseSharePort(parsed.URL.Port())
	if err != nil {
		return nil, "", 0, err
	}
	return parsed, host, port, nil
}

func parseBaseURLWithRetry(baseURI string) (*url.URL, error) {
	parsed, err := url.Parse(baseURI)
	if err != nil {
		// Retry after escaping stray '%' characters (e.g. unescaped '%' in password).
		sanitized := escapeStrayPercent(baseURI)
		if sanitized != baseURI {
			parsed, err = url.Parse(sanitized)
		}
		if err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

func newParsedShareURI(scheme string, link *url.URL, rawQuery, fragment string) *parsedShareURI {
	link.Fragment = fragment
	link.RawQuery = rawQuery
	return &parsedShareURI{
		Scheme:   scheme,
		URL:      link,
		Query:    parseShareQuery(rawQuery),
		Fragment: fragment,
	}
}

// decodedUserInfo returns RFC 3986 percent-decoded userinfo from u.User without
// converting '+' into space (unlike url.QueryUnescape).
func decodedUserInfo(u *url.URL) string {
	if u == nil || u.User == nil {
		return ""
	}
	if password, ok := u.User.Password(); ok {
		return u.User.Username() + ":" + password
	}
	return u.User.Username()
}

// parseUserPassUserInfo decodes plain user:pass, percent-encoded user%3Apass,
// or Base64(user:pass) credentials from url.Userinfo.
func parseUserPassUserInfo(user *url.Userinfo, req userInfoRequirement) (string, string, error) {
	requireBoth := req == userInfoRequireBoth
	if user == nil {
		if requireBoth {
			return "", "", fmt.Errorf("missing user info")
		}
		return "", "", nil
	}
	if password, ok := user.Password(); ok {
		username := user.Username()
		if requireBoth && (username == "" || password == "") {
			return "", "", fmt.Errorf("missing user info field")
		}
		return username, password, nil
	}
	raw := user.Username()
	if raw == "" {
		if requireBoth {
			return "", "", fmt.Errorf("missing user info")
		}
		return "", "", nil
	}
	if left, right, ok := strings.Cut(raw, ":"); ok {
		if requireBoth && (left == "" || right == "") {
			return "", "", fmt.Errorf("missing user info field")
		}
		return left, right, nil
	}
	decoded, err := decodeBase64Text(raw)
	if err != nil {
		return "", "", err
	}
	left, right, ok := strings.Cut(decoded, ":")
	if !ok || (requireBoth && (left == "" || right == "")) {
		return "", "", fmt.Errorf("unsupported user info")
	}
	return left, right, nil
}

type legacyShareParts struct {
	encoded  string
	rawQuery string
	fragment string
}

// peelLegacyShareLink strips "scheme://", "#fragment", optional "?query",
// surrounding whitespace, and trailing slashes from legacy Base64 share links
// (such as legacy vmess://, ss://, and socks://).
func peelLegacyShareLink(raw string) (legacyShareParts, bool) {
	_, rest, found := strings.Cut(raw, "://")
	if !found {
		return legacyShareParts{}, false
	}
	body, fragment := splitShareFragment(rest)
	encodedPart, rawQuery, _ := strings.Cut(body, "?")
	encoded := strings.TrimRight(strings.TrimSpace(encodedPart), "/")
	if encoded == "" {
		return legacyShareParts{}, false
	}
	return legacyShareParts{
		encoded:  encoded,
		rawQuery: rawQuery,
		fragment: fragment,
	}, true
}

type legacyUserHostPort struct {
	left  string
	right string
	host  string
	port  uint16
}

// splitLegacyUserHostPort parses a decoded "left:right@host:port" payload,
// splitting on the last '@' because passwords may contain '@'.
func splitLegacyUserHostPort(decoded string, req userInfoRequirement) (legacyUserHostPort, error) {
	requireBoth := req == userInfoRequireBoth
	at := strings.LastIndexByte(decoded, '@')
	if at <= 0 || at == len(decoded)-1 {
		return legacyUserHostPort{}, errInvalidShareURI
	}
	left, right, ok := strings.Cut(decoded[:at], ":")
	if !ok || (requireBoth && (left == "" || right == "")) {
		return legacyUserHostPort{}, fmt.Errorf("invalid legacy userinfo")
	}
	host, port, err := splitHostPortStrict(decoded[at+1:])
	if err != nil {
		return legacyUserHostPort{}, err
	}
	return legacyUserHostPort{
		left:  left,
		right: right,
		host:  host,
		port:  port,
	}, nil
}

type shareQuery struct {
	// raw maps lowercased keys to the first raw (undecoded) value seen.
	raw map[string]string
}

func parseShareQuery(rawQuery string) shareQuery {
	q := shareQuery{raw: make(map[string]string)}
	rawQuery = strings.TrimPrefix(rawQuery, "?")
	if rawQuery == "" {
		return q
	}
	for part := range strings.SplitSeq(rawQuery, "&") {
		if part == "" {
			continue
		}
		keyRaw, valRaw, hasEq := strings.Cut(part, "=")
		if !hasEq {
			continue
		}
		key := strings.ToLower(lenientPathUnescape(keyRaw))
		if key == "" {
			continue
		}
		if _, exists := q.raw[key]; !exists {
			q.raw[key] = valRaw
		}
	}
	return q
}

func (q shareQuery) Len() int {
	return len(q.raw)
}

func (q shareQuery) Has(key string) bool {
	_, ok := q.raw[strings.ToLower(key)]
	return ok
}

// Get decodes the first value for key (case-insensitive), decoding %XX and '+'
// as space (compatible with application/x-www-form-urlencoded encoders such as
// Go's url.Values.Encode), while leaving malformed '%' sequences literal.
func (q shareQuery) Get(key string) string {
	val, ok := q.raw[strings.ToLower(key)]
	if !ok {
		return ""
	}
	return lenientQueryUnescape(val)
}

// GetPercentDecoded decodes the first value for key (case-insensitive) using
// RFC 3986 path-style percent-decoding: %XX sequences are decoded once, '+'
// stays literal (essential for Base64 keys, ECH, obfs passwords, and SIP002
// plugin arguments), and malformed '%' sequences stay literal.
func (q shareQuery) GetPercentDecoded(key string) string {
	val, ok := q.raw[strings.ToLower(key)]
	if !ok {
		return ""
	}
	return lenientPathUnescape(val)
}

func splitShareFragment(raw string) (body, fragment string) {
	mainPart, rawFragment, hasFragment := strings.Cut(raw, "#")
	if !hasFragment {
		return mainPart, ""
	}
	return mainPart, stripShareFragmentMetadata(lenientPathUnescape(rawFragment))
}

// stripShareFragmentMetadata removes a trailing Remnawave serverDescription
// metadata parameter (e.g. "#Poland?serverDescription=<b64>") from a decoded
// share-link fragment while preserving ordinary '?' characters in node names.
func stripShareFragmentMetadata(fragment string) string {
	if before, _, ok := strings.Cut(fragment, "?serverDescription="); ok {
		return strings.TrimRightFunc(before, unicode.IsSpace)
	}
	const ampKey = "&serverDescription="
	if idx := strings.Index(fragment, ampKey); idx >= 0 && strings.Contains(fragment[:idx], "?") {
		rest := fragment[idx+len(ampKey):]
		if _, tail, hasMore := strings.Cut(rest, "&"); hasMore {
			return fragment[:idx] + "&" + tail
		}
		return strings.TrimRightFunc(fragment[:idx], unicode.IsSpace)
	}
	return fragment
}

func lenientPathUnescape(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	decoded, err := url.PathUnescape(escapeStrayPercent(s))
	if err != nil {
		return s
	}
	return decoded
}

func lenientQueryUnescape(s string) string {
	if !strings.ContainsAny(s, "%+") {
		return s
	}
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	decoded, err := url.QueryUnescape(escapeStrayPercent(s))
	if err != nil {
		return s
	}
	return decoded
}

// escapeStrayPercent replaces any '%' that is not followed by two ASCII hex
// digits with "%25" so standard percent-unescapers decode valid escapes and
// preserve bare '%' literals (such as "100%" in remarks or passwords).
func escapeStrayPercent(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && (i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2])) {
			b.WriteString("%25")
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// escapeUserInfoSlash percent-encodes unescaped '/' characters inside userinfo
// before '@' (common in unescaped Base64 WireGuard private keys, SS-2022 keys,
// and passwords) when the host component after '@' has no non-root path.
func escapeUserInfoSlash(authorityAndPath string) string {
	at := strings.LastIndexByte(authorityAndPath, '@')
	if at <= 0 {
		return authorityAndPath
	}
	userInfo := authorityAndPath[:at]
	if !strings.ContainsRune(userInfo, '/') {
		return authorityAndPath
	}
	hostPart := authorityAndPath[at+1:]
	if strings.ContainsRune(strings.TrimSuffix(hostPart, "/"), '/') {
		return authorityAndPath
	}
	return strings.ReplaceAll(userInfo, "/", "%2F") + "@" + hostPart
}
