package sonarlocal

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// allowedCoverageEnvKeys is the fail-closed allowlist for coverage build/test
// subprocesses. The list only contains noncredential runtime, toolchain,
// temporary-directory, locale, TLS and cache configuration; arbitrary parent
// environment variables are never forwarded.
var allowedCoverageEnvKeys = map[string]struct{}{
	// Cross-platform runtime and command discovery.
	"PATH": {}, "PATHEXT": {}, "COMSPEC": {}, "SYSTEMROOT": {}, "SYSTEMDRIVE": {}, "WINDIR": {},
	"HOME": {}, "USERPROFILE": {}, "HOMEDRIVE": {}, "HOMEPATH": {}, "APPDATA": {}, "LOCALAPPDATA": {},
	"XDG_CACHE_HOME": {}, "XDG_CONFIG_HOME": {}, "XDG_DATA_HOME": {}, "XDG_STATE_HOME": {},
	"TMPDIR": {}, "TMP": {}, "TEMP": {},
	"LANG": {}, "LC_ALL": {}, "LC_CTYPE": {}, "TZ": {}, "CI": {}, "NO_COLOR": {},
	"SSL_CERT_FILE": {}, "SSL_CERT_DIR": {}, "NODE_EXTRA_CA_CERTS": {}, "REQUESTS_CA_BUNDLE": {}, "CURL_CA_BUNDLE": {},
	"HTTP_PROXY": {}, "HTTPS_PROXY": {}, "NO_PROXY": {}, "ALL_PROXY": {},

	// Go toolchain.
	"GOROOT": {}, "GOPATH": {}, "GOCACHE": {}, "GOMODCACHE": {}, "GOENV": {}, "GOFLAGS": {},
	"GOTOOLCHAIN": {}, "GOWORK": {}, "GOPROXY": {}, "GONOPROXY": {}, "GONOSUMDB": {},
	"GOPRIVATE": {}, "GOSUMDB": {}, "GOVCS": {}, "GOOS": {}, "GOARCH": {}, "GO111MODULE": {},
	"CGO_ENABLED": {}, "CC": {}, "CXX": {}, "AR": {}, "PKG_CONFIG": {}, "GOMAXPROCS": {}, "GOEXPERIMENT": {},

	// Python toolchain.
	"VIRTUAL_ENV": {}, "CONDA_PREFIX": {}, "PYTHONHOME": {}, "PYTHONPATH": {}, "PYTHONUSERBASE": {},
	"PYTHONIOENCODING": {}, "PYTHONUTF8": {}, "PYTHONDONTWRITEBYTECODE": {}, "PYTHONHASHSEED": {},
	"PYTHONUNBUFFERED": {}, "PYTHONWARNINGS": {}, "PYTEST_ADDOPTS": {},

	// Node/JavaScript/TypeScript, pnpm and Nx configuration. Credential-bearing
	// variables such as NX_CLOUD_ACCESS_TOKEN or npm auth tokens are excluded.
	"NODE_ENV": {}, "NODE_OPTIONS": {}, "NODE_PATH": {},
	"NPM_CONFIG_CACHE": {}, "NPM_CONFIG_USERCONFIG": {}, "NPM_CONFIG_REGISTRY": {},
	"NPM_CONFIG_PREFIX": {}, "NPM_CONFIG_OFFLINE": {}, "NPM_CONFIG_PREFER_OFFLINE": {},
	"NPM_CONFIG_FUND": {}, "NPM_CONFIG_AUDIT": {},
	"PNPM_HOME": {}, "PNPM_STORE_DIR": {}, "PNPM_CACHE_DIR": {}, "COREPACK_HOME": {},
	"NX_DAEMON": {}, "NX_NO_CLOUD": {}, "NX_SKIP_NX_CACHE": {}, "NX_CACHE_DIRECTORY": {}, "NX_PARALLEL": {},
	"NX_MAX_PARALLEL": {}, "NX_TASKS_RUNNER_OPTIONS": {}, "NX_VERBOSE_LOGGING": {}, "NX_DRY_RUN": {},
}

// coverageEnvValueValidators constrain free-form, structured or argument-like
// allowlisted variables. Validation is fail-closed: malformed or unsupported
// values are dropped rather than forwarded to coverage subprocesses.
var coverageEnvValueValidators = map[string]func(string) bool{
	"GOFLAGS":                 validArgumentEnvironmentValue,
	"NODE_OPTIONS":            validArgumentEnvironmentValue,
	"PYTEST_ADDOPTS":          validArgumentEnvironmentValue,
	"NX_NO_CLOUD":             validBooleanEnvironmentValue,
	"NX_TASKS_RUNNER_OPTIONS": validNXRunnerOptionsEnvironmentValue,
}

// Lowercase aliases recognized by relevant Unix tools.
var lowerCoverageEnvAliases = map[string]struct{}{
	"http_proxy": {}, "https_proxy": {}, "no_proxy": {}, "all_proxy": {},
	"npm_config_cache": {}, "npm_config_userconfig": {}, "npm_config_registry": {},
	"npm_config_prefix": {}, "npm_config_offline": {}, "npm_config_prefer_offline": {},
	"npm_config_fund": {}, "npm_config_audit": {},
}

var (
	urlCredentialPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s/?#@]*@`)
	// credentialValuePattern catches assignments found in connection strings,
	// URLs (SAS signatures), headers and common provider credential values.
	credentialValuePattern = regexp.MustCompile(`(?i)(?:^|[\s;&?,:"'(\[=])["']?[a-z0-9_.-]*(?:token|secret|password|passwd|passphrase|credential|authorization|auth|signature|sas|sig|account[_-]?key|access[_-]?key|api[_-]?key|storage[_-]?key|private[_-]?key|shared[_-]?access[_-]?key)[a-z0-9_.-]*["']?\s*[:=]\s*["']?[^\s;&,"']+`)
	providerTokenPattern   = regexp.MustCompile(`(?i)\b(?:gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|akia[0-9a-z]{16}|asia[0-9a-z]{16}|xox[baprs]-[a-z0-9-]{10,}|aiza[0-9a-z_-]{35})\b`)
	privateKeyValuePattern = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	storageKeyValuePattern = regexp.MustCompile(`^[A-Za-z0-9+/]{86}==$`)
)

func safeSubprocessEnvironment() []string {
	return safeSubprocessEnvironmentFor(os.Environ(), runtime.GOOS)
}

func coverageEnvironment() []string {
	return safeSubprocessEnvironment()
}

// safeSubprocessEnvironmentFor builds a deterministic allowlisted environment
// for the target platform. Windows environment names are case-insensitive and
// drive-specific "=C:" entries are ignored; other platforms allow canonical
// uppercase names plus explicitly documented lowercase tool aliases.
func safeSubprocessEnvironmentFor(environ []string, goos string) []string {
	caseInsensitive := goos == "windows"
	filtered := make(map[string]string, len(environ))
	for _, entry := range environ {
		key, value, found := strings.Cut(entry, "=")
		if !found || key == "" || (caseInsensitive && strings.HasPrefix(key, "=")) {
			continue
		}
		if !coverageEnvKeyAllowed(key, caseInsensitive) || isSensitiveEnvKey(key) || !coverageEnvValueAllowed(key, value) {
			continue
		}
		lookupKey := key
		if caseInsensitive {
			lookupKey = strings.ToUpper(key)
		}
		filtered[lookupKey] = key + "=" + value
	}
	keys := make([]string, 0, len(filtered))
	for key := range filtered {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]string, 0, len(keys))
	for _, key := range keys {
		result = append(result, filtered[key])
	}
	return result
}

func coverageEnvKeyAllowed(key string, caseInsensitive bool) bool {
	upper := strings.ToUpper(key)
	if _, ok := allowedCoverageEnvKeys[upper]; !ok {
		return false
	}
	if caseInsensitive || key == upper {
		return true
	}
	_, ok := lowerCoverageEnvAliases[key]
	return ok
}

func coverageEnvValueAllowed(key, value string) bool {
	if validator, ok := coverageEnvValueValidators[strings.ToUpper(key)]; ok && !validator(value) {
		return false
	}
	return !isSensitiveEnvValue(value)
}

func validBooleanEnvironmentValue(value string) bool {
	return value == "true" || value == "false"
}

func validNXRunnerOptionsEnvironmentValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "{") {
		return false
	}
	return validStructuredJSONValue(trimmed, 0)
}

func validStructuredJSONValue(value string, depth int) bool {
	if depth > 32 {
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	payload, ok := decodeStructuredJSONValue(decoder, 0)
	if !ok {
		return false
	}
	if _, err := decoder.Token(); err != io.EOF {
		return false
	}
	return structuredJSONValueSafe(payload, depth)
}

func decodeStructuredJSONValue(decoder *json.Decoder, depth int) (any, bool) {
	if depth > 64 {
		return nil, false
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return token, true
	}
	switch delimiter {
	case '{':
		return decodeStructuredJSONObject(decoder, depth+1)
	case '[':
		return decodeStructuredJSONArray(decoder, depth+1)
	default:
		return nil, false
	}
}

func decodeStructuredJSONObject(decoder *json.Decoder, depth int) (any, bool) {
	object := make(map[string]any)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, false
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, false
		}
		if _, duplicate := object[key]; duplicate {
			return nil, false
		}
		nested, ok := decodeStructuredJSONValue(decoder, depth)
		if !ok {
			return nil, false
		}
		object[key] = nested
	}
	closing, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	delimiter, ok := closing.(json.Delim)
	if !ok || delimiter != '}' {
		return nil, false
	}
	return object, true
}

func decodeStructuredJSONArray(decoder *json.Decoder, depth int) (any, bool) {
	values := make([]any, 0)
	for decoder.More() {
		nested, ok := decodeStructuredJSONValue(decoder, depth)
		if !ok {
			return nil, false
		}
		values = append(values, nested)
	}
	closing, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	delimiter, ok := closing.(json.Delim)
	if !ok || delimiter != ']' {
		return nil, false
	}
	return values, true
}

func structuredJSONValueSafe(value any, depth int) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			if strings.TrimSpace(key) == "" || isSensitiveEnvKey(key) || isSensitiveOptionName(key) || !structuredJSONValueSafe(nested, depth) {
				return false
			}
		}
		return true
	case []any:
		for _, nested := range typed {
			if !structuredJSONValueSafe(nested, depth) {
				return false
			}
		}
		return true
	case string:
		return structuredJSONStringSafe(typed, depth)
	case json.Number, bool, nil:
		return true
	default:
		return false
	}
}

func structuredJSONStringSafe(value string, depth int) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if !validStructuredJSONValue(trimmed, depth+1) {
			return false
		}
	}
	if isSensitiveEnvValue(value) {
		return false
	}
	if needsNestedArgumentValidation(trimmed) {
		return validArgumentEnvironmentValue(value)
	}
	return true
}

func validArgumentEnvironmentValue(value string) bool {
	tokens, ok := splitEnvironmentArguments(value)
	if !ok {
		return false
	}
	return environmentArgumentsSafe(tokens)
}

func splitEnvironmentArguments(value string) ([]string, bool) {
	var tokens []string
	for len(value) > 0 {
		for len(value) > 0 && isArgumentWhitespace(value[0]) {
			value = value[1:]
		}
		if value == "" {
			break
		}
		token, rest, ok := readEnvironmentArgument(value)
		if !ok {
			return nil, false
		}
		tokens = append(tokens, token)
		value = rest
	}
	return tokens, true
}

func readEnvironmentArgument(value string) (string, string, bool) {
	var current strings.Builder
	for index := 0; index < len(value); {
		character := value[index]
		switch {
		case character == 0:
			return "", "", false
		case isArgumentQuote(character):
			next, ok := appendQuotedArgument(value, index, character, &current)
			if !ok {
				return "", "", false
			}
			index = next
		case isArgumentWhitespace(character):
			return current.String(), value[index+1:], true
		case character == '\\':
			next, ok := appendEscapedArgumentCharacter(value, index, &current)
			if !ok {
				return "", "", false
			}
			index = next
		default:
			current.WriteByte(character)
			index++
		}
	}
	return current.String(), "", true
}

func appendQuotedArgument(value string, start int, quote byte, current *strings.Builder) (int, bool) {
	for index := start + 1; index < len(value); index++ {
		character := value[index]
		if character == 0 {
			return 0, false
		}
		if character == quote {
			return index + 1, true
		}
		if character == '\\' && quote != '\'' {
			if index+1 >= len(value) {
				return 0, false
			}
			index++
			character = value[index]
		}
		current.WriteByte(character)
	}
	return 0, false
}

func appendEscapedArgumentCharacter(value string, index int, current *strings.Builder) (int, bool) {
	if index+1 >= len(value) || value[index+1] == 0 {
		return 0, false
	}
	current.WriteByte(value[index+1])
	return index + 2, true
}

func isArgumentWhitespace(character byte) bool {
	return character == ' ' || character == '\t' || character == '\n' || character == '\r'
}

func isArgumentQuote(character byte) bool {
	return character == '\'' || character == '"'
}

func environmentArgumentsSafe(tokens []string) bool {
	for _, token := range tokens {
		if !environmentArgumentSafe(token) {
			return false
		}
	}
	return true
}

func environmentArgumentSafe(token string) bool {
	if isSensitiveEnvValue(token) || (strings.HasPrefix(token, "-") && isSensitiveOptionName(token)) {
		return false
	}
	separator := strings.IndexByte(token, '=')
	if separator < 0 {
		return true
	}
	key, value := token[:separator], token[separator+1:]
	if isSensitiveOptionName(key) || isSensitiveEnvValue(value) {
		return false
	}
	if needsNestedArgumentValidation(value) {
		return validArgumentEnvironmentValue(value)
	}
	return true
}

func needsNestedArgumentValidation(value string) bool {
	if strings.HasPrefix(value, "-") || strings.Contains(value, "--") {
		return true
	}
	for index := 0; index < len(value); index++ {
		if value[index] == '-' && (index == 0 || isArgumentWhitespace(value[index-1])) {
			return true
		}
	}
	return false
}

func isSensitiveOptionName(name string) bool {
	trimmed := strings.TrimLeft(name, "-")
	if separator := strings.IndexAny(trimmed, "=:"); separator >= 0 {
		trimmed = trimmed[:separator]
	}
	if trimmed == "" {
		return false
	}
	if isSensitiveEnvKey(trimmed) {
		return true
	}
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
	for _, field := range fields {
		switch strings.ToUpper(field) {
		case "PASS", "PW", "PWD", "PASSPHRASE":
			return true
		}
	}
	return false
}

// isSensitiveEnvKey identifies credential-bearing environment names,
// including connection strings, credential-bearing URLs, SAS values, storage
// keys and conventional provider credentials.
func isSensitiveEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	if upper == "" {
		return false
	}
	normalized := strings.NewReplacer("_", "", "-", "", ".", "", " ", "").Replace(upper)
	for _, fragment := range []string{
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASSPHRASE", "CREDENTIAL",
		"PRIVATEKEY", "APIKEY", "ACCESSKEY", "ACCOUNTKEY", "STORAGEKEY",
		"SHAREDACCESS", "CONNECTIONSTRING", "CONNSTR", "AUTHORIZATION",
	} {
		if strings.Contains(normalized, fragment) {
			return true
		}
	}
	for _, suffix := range []string{"URL", "URI", "DSN", "SAS"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	for _, token := range strings.FieldsFunc(upper, func(r rune) bool {
		return !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
	}) {
		switch token {
		case "AUTH", "BEARER", "KEY", "TOKEN", "SECRET", "SECRETS", "PASSWORD", "PASSWD",
			"CREDENTIAL", "CREDENTIALS", "SAS", "SIG", "SIGNATURE", "CONNECTION", "CONNECTIONSTRING":
			return true
		}
	}
	return false
}

func isSensitiveEnvValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	return urlCredentialPattern.MatchString(trimmed) ||
		credentialValuePattern.MatchString(trimmed) ||
		providerTokenPattern.MatchString(trimmed) ||
		privateKeyValuePattern.MatchString(trimmed) ||
		storageKeyValuePattern.MatchString(trimmed)
}
