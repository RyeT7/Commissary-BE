package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parse(t *testing.T, body string) map[string]string {
	t.Helper()
	got, err := parseDotenv(strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return got
}

func TestParseIgnoresBlanksAndComments(t *testing.T) {
	got := parse(t, "\n# a comment\n\n   # indented comment\nKEY=value\n")
	if len(got) != 1 || got["KEY"] != "value" {
		t.Errorf("got %v, want only KEY=value", got)
	}
}

func TestParseAcceptsExportPrefix(t *testing.T) {
	got := parse(t, "export DATABASE_URL=postgres://localhost/db\n")
	if got["DATABASE_URL"] != "postgres://localhost/db" {
		t.Errorf("got %q, want the URL with the export prefix stripped", got["DATABASE_URL"])
	}
}

func TestParseTrimsSurroundingWhitespace(t *testing.T) {
	got := parse(t, "  KEY   =   value  \n")
	if got["KEY"] != "value" {
		t.Errorf("got %q, want %q", got["KEY"], "value")
	}
}

func TestParseStripsInlineComments(t *testing.T) {
	got := parse(t, "WORKER_COUNT=2 # two workers\n")
	if got["WORKER_COUNT"] != "2" {
		t.Errorf("got %q, want %q", got["WORKER_COUNT"], "2")
	}
}

func TestParseKeepsQuotedHash(t *testing.T) {
	got := parse(t, "B=\"pass # word\"\nC='pass # word'\n")
	if got["B"] != "pass # word" || got["C"] != "pass # word" {
		t.Errorf("got B=%q C=%q; a quoted # must be preserved", got["B"], got["C"])
	}
}

func TestParseQuoting(t *testing.T) {
	got := parse(t, `A="double"
B='single'
C="line\none"
D='raw\nliteral'
E=
`)
	cases := map[string]string{
		"A": "double",
		"B": "single",
		"C": "line\none",
		"D": `raw\nliteral`,
		"E": "",
	}
	for key, want := range cases {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
}

func TestParseStripsUTF8BOM(t *testing.T) {
	got := parse(t, "\ufeffAPP_ENV=development\nHTTP_ADDR=:8080\n")
	if got["APP_ENV"] != "development" {
		t.Fatalf("got %v; a file saved as UTF-8 with BOM (the PowerShell default) must still parse", got)
	}
}

func TestParseHandlesCRLF(t *testing.T) {
	got := parse(t, "A=1\r\nB=2\r\n")
	if got["A"] != "1" || got["B"] != "2" {
		t.Errorf("got %v, want A=1 B=2 with the carriage returns stripped", got)
	}
}

func TestParseHandlesMultilineValues(t *testing.T) {
	got := parse(t, "KEY=\"line1\nline2\"\n")
	if got["KEY"] != "line1\nline2" {
		t.Errorf("got %q, want a value spanning two lines", got["KEY"])
	}
}

func TestParseHandlesLongValues(t *testing.T) {
	long := strings.Repeat("x", 70000)
	got := parse(t, "KEY="+long+"\n")
	if got["KEY"] != long {
		t.Errorf("a 70KB value was truncated or dropped (len %d)", len(got["KEY"]))
	}
}

func TestParseExpandsVariableReferences(t *testing.T) {
	got := parse(t, "HOST=db\nURL=postgres://${HOST}/x\n")
	if got["URL"] != "postgres://db/x" {
		t.Errorf("URL = %q, want ${HOST} expanded", got["URL"])
	}
}

func TestParseRejectsMalformedLines(t *testing.T) {
	if _, err := parseDotenv(strings.NewReader("NOT_AN_ASSIGNMENT\n")); err == nil {
		t.Error("a line with no '=' should be an error, not silently skipped")
	}
}

func TestParseEnvAliasesAndDefault(t *testing.T) {
	for _, raw := range []string{"production", "PRODUCTION", " prod "} {
		if ParseEnv(raw) != EnvProduction {
			t.Errorf("ParseEnv(%q) should be production", raw)
		}
	}
	for _, raw := range []string{"", "development", "dev", "anything-else"} {
		if ParseEnv(raw) != EnvDevelopment {
			t.Errorf("ParseEnv(%q) should fall back to development", raw)
		}
	}
}

func writeEnvFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestLoadDotenvReadsTheSingleFile(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, ".env", "HTTP_ADDR=:9999\n")
	writeEnvFile(t, dir, ".env.development", "HTTP_ADDR=:1111\n")
	t.Chdir(dir)

	t.Setenv(EnvVar, "development")
	t.Setenv("HTTP_ADDR", "")
	os.Unsetenv("HTTP_ADDR")

	res, err := LoadDotenv()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if res.Path != DefaultFile || !res.Found {
		t.Fatalf("loaded %+v, want .env", res)
	}
	if os.Getenv("HTTP_ADDR") != ":9999" {
		t.Errorf("HTTP_ADDR = %q; .env is the only file read, whatever APP_ENV says",
			os.Getenv("HTTP_ADDR"))
	}
}

func TestAppEnvInsideTheFileSelectsProductionBehaviour(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, ".env", "APP_ENV=production\n")
	t.Chdir(dir)

	t.Setenv(EnvVar, "")
	os.Unsetenv(EnvVar)
	t.Setenv("COOKIE_SECURE", "")
	os.Unsetenv("COOKIE_SECURE")

	if _, err := LoadDotenv(); err != nil {
		t.Fatalf("load: %v", err)
	}
	cfg := FromEnv()
	if cfg.Env != EnvProduction {
		t.Errorf("Env = %q; APP_ENV set in .env must take effect", cfg.Env)
	}
	if !cfg.SecureCookies {
		t.Error("production mode declared in .env should still harden the cookie default")
	}
}

func TestLoadDotenvDoesNotOverrideTheProcessEnvironment(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, ".env", "HTTP_ADDR=:9999\nBLOB_DIR=/from/file\n")
	t.Chdir(dir)

	t.Setenv(EnvVar, "production")
	t.Setenv("HTTP_ADDR", ":8080")
	os.Unsetenv("BLOB_DIR")

	res, err := LoadDotenv()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if os.Getenv("HTTP_ADDR") != ":8080" {
		t.Errorf("HTTP_ADDR = %q; a real environment variable must win over the file",
			os.Getenv("HTTP_ADDR"))
	}
	if os.Getenv("BLOB_DIR") != "/from/file" {
		t.Errorf("BLOB_DIR = %q; unset variables should come from the file", os.Getenv("BLOB_DIR"))
	}
	if res.Loaded != 1 || res.Skipped != 1 {
		t.Errorf("loaded=%d skipped=%d, want 1 and 1", res.Loaded, res.Skipped)
	}
}

func TestLoadDotenvTreatsAMissingFileAsFine(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(EnvVar, "production")

	res, err := LoadDotenv()
	if err != nil {
		t.Fatalf("a missing env file must not be an error, got %v", err)
	}
	if res.Found {
		t.Error("Found should be false when no file exists")
	}
}

func TestLoadDotenvReportsTheFileInParseErrors(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, ".env", "GOOD=1\nBROKEN\n")
	t.Chdir(dir)
	t.Setenv(EnvVar, "production")

	_, err := LoadDotenv()
	if err == nil {
		t.Fatal("a malformed env file should fail the boot, not be ignored")
	}
	if !strings.Contains(err.Error(), ".env") {
		t.Errorf("error %q should name the offending file", err)
	}
}

func TestLoadDotenvHonoursEnvFileOverride(t *testing.T) {
	dir := t.TempDir()
	writeEnvFile(t, dir, "custom.env", "TRANSCODE_TMP_DIR=/from/custom\n")
	t.Chdir(dir)

	t.Setenv(EnvVar, "production")
	t.Setenv(EnvFileVar, "custom.env")
	os.Unsetenv("TRANSCODE_TMP_DIR")

	res, err := LoadDotenv()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if res.Path != "custom.env" || os.Getenv("TRANSCODE_TMP_DIR") != "/from/custom" {
		t.Errorf("ENV_FILE override ignored: %+v", res)
	}
}

func TestProductionDefaultsAndWarnings(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(EnvVar, "production")
	os.Unsetenv("COOKIE_SECURE")
	os.Unsetenv("VIEW_SALT")

	cfg := FromEnv()
	if !cfg.SecureCookies {
		t.Error("production should default COOKIE_SECURE to on")
	}

	warnings := strings.Join(cfg.Warnings(), "\n")
	if !strings.Contains(warnings, "VIEW_SALT") {
		t.Error("an unset VIEW_SALT should warn in production")
	}
	if !strings.Contains(warnings, "ALLOWED_ORIGIN") {
		t.Error("a localhost ALLOWED_ORIGIN should warn in production")
	}
	if strings.Contains(warnings, "COOKIE_SECURE") {
		t.Error("COOKIE_SECURE defaults on in production, so it should not warn")
	}
}

func TestCookieSecureCanBeTurnedOffExplicitly(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(EnvVar, "production")
	t.Setenv("COOKIE_SECURE", "false")

	cfg := FromEnv()
	if cfg.SecureCookies {
		t.Error("COOKIE_SECURE=false must override the production default")
	}
	if !strings.Contains(strings.Join(cfg.Warnings(), "\n"), "COOKIE_SECURE") {
		t.Error("turning COOKIE_SECURE off in production should warn")
	}
}

func TestDevelopmentHasNoWarnings(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv(EnvVar, "development")

	if got := FromEnv().Warnings(); len(got) != 0 {
		t.Errorf("development produced warnings %v, want none", got)
	}
}
