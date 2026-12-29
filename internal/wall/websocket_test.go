package wall

import (
	"errors"
	"testing"
)

func TestLiveFragmentRouteAllowlist(t *testing.T) {
	for _, path := range []string{"/", "/?view=blocked&q=test", "/guidance", "/settings/guidance", "/cards/0123456789abcdef0123456789abcdef?after=10", ""} {
		if _, _, e := validFragmentPath(path); e != nil {
			t.Fatal(path, e)
		}
	}
	for _, path := range []string{"/agents", "/settings/account", "/settings/agents", "/settings/tags", "/oauth/consent", "/images/1", "/login", "//other.test/", "https://other.test/", "/cards/not-hex", "/cards/0123456789abcdef0123456789abcdef/update", "/%2e%2e/agents"} {
		if _, _, e := validFragmentPath(path); !errors.Is(e, ErrInvalid) {
			t.Fatal(path, e)
		}
	}
}
