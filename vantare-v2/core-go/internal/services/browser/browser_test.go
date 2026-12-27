package browser

import (
	"errors"
	"slices"
	"testing"

	"golang.org/x/sys/windows"

	"vantare/core/internal/services"
)

func TestAssociationsAndRegisteredExecutables(t *testing.T) {
	for _, picker := range []string{"", "Unknown", "Undecided", "undecided", `Applications\OpenWith.exe`} {
		if isAssociation(picker) {
			t.Error(picker)
		}
	}
	for _, browser := range []string{"MSEdgeHTM", "FirefoxURL-fixture", "AppXBrowserFixture"} {
		if !isAssociation(browser) {
			t.Error(browser)
		}
	}
	if got := executable(`"C:\Program Files\Google\Chrome\chrome.exe" -- "%1"`); got != `C:\Program Files\Google\Chrome\chrome.exe` {
		t.Fatal(got)
	}
	for _, invalid := range []string{"", "chrome.exe", `C:\browser.cmd`, `"C:\Windows\System32\cmd.exe" /c chrome`,
		`"C:\Windows\System32\OpenWith.exe" "%1"`} {
		if executable(invalid) != "" {
			t.Error(invalid)
		}
	}
	if handlerAvailable("vantare-qa-unregistered-protocol") {
		t.Fatal("protocolo sin registrar")
	}
}

func TestFallbackOrderAndArguments(t *testing.T) {
	var chosen string
	start := func(b installed) error { chosen = b.name; return nil }
	no := func() error { return services.ErrBrowserUnavailable }
	if err := withFallback(no, func() error { return tryRegistered([]installed{{name: "Google Chrome"}}, start) }); err != nil || chosen != "Google Chrome" {
		t.Fatal(err)
	}
	if err := withFallback(func() error { return nil }, func() error { t.Fatal("no se consulta"); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := withFallback(no, func() error { return tryRegistered(nil, start) }); err != services.ErrBrowserUnavailable {
		t.Fatal(err)
	}
	url := `https://issuer.invalid/authorize?state=a&extra=%22a%20b%22%5C%26%7C%3E%25`
	command := launch(`C:\Program Files\Chrome\chrome.exe`, url, true)
	if !slices.Equal(command.Args[1:], []string{url}) || command.SysProcAttr.CreationFlags != windows.CREATE_BREAKAWAY_FROM_JOB {
		t.Fatal(command.Args)
	}
	names := []string{"Other", "OperaStable", "Brave", "Firefox", "Microsoft Edge", "Google Chrome"}
	slices.SortFunc(names, func(a, b string) int { return priority(a) - priority(b) })
	if !slices.Equal(names, []string{"Google Chrome", "Microsoft Edge", "Firefox", "Brave", "OperaStable", "Other"}) {
		t.Fatal(names)
	}
}

func TestDeniedBreakawayRetriesOnce(t *testing.T) {
	denied, missing := error(windows.ERROR_ACCESS_DENIED), error(windows.ERROR_FILE_NOT_FOUND)
	for _, c := range []struct {
		errors []error
		want   []bool
	}{{[]error{denied, nil}, []bool{true, false}}, {[]error{denied, denied}, []bool{true, false}},
		{[]error{missing}, []bool{true}}, {[]error{nil}, []bool{true}}} {
		var attempts []bool
		got := spawnBreakaway(func(breakaway bool) error {
			attempts = append(attempts, breakaway)
			return c.errors[len(attempts)-1]
		})
		if !slices.Equal(attempts, c.want) || !errors.Is(got, c.errors[len(attempts)-1]) {
			t.Error(c, attempts, got)
		}
	}
}
