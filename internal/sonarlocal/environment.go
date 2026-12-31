package sonarlocal

import (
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
	"NX_DAEMON": {}, "NX_SKIP_NX_CACHE": {}, "NX_CACHE_DIRECTORY": {}, "NX_PARALLEL": {},
	"NX_MAX_PARALLEL": {}, "NX_TASKS_RUNNER_OPTIONS": {}, "NX_VERBOSE_LOGGING": {}, "NX_DRY_RUN": {},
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
	credentialValuePattern = regexp.MustCompile(`(?i)(?:^|[\s;&?,:"'(\[=])[a-z0-9_.-]*(?:token|secret|password|passwd|credential|authorization|auth|signature|sas|sig|account[_-]?key|access[_-]?key|api[_-]?key|storage[_-]?key|private[_-]?key|shared[_-]?access[_-]?key)[a-z0-9_.-]*\s*[:=]\s*[^\s;&,"']+`)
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
		if !coverageEnvKeyAllowed(key, caseInsensitive) || isSensitiveEnvKey(key) || isSensitiveEnvValue(value) {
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
		"TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL",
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
