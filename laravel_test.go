package blade_test

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	blade "github.com/lavluda/phpblade"
)

// plain is like a Stringable: an object that prints as text, not as HTML.
type plain struct{ blade.Record }

func (*plain) String() string { return `"><i>&amp;'` }

// TestMatchesLaravel compares renders with the output of real Laravel, recorded
// by testdata/laravel/generate.php.
func TestMatchesLaravel(t *testing.T) {
	data, err := os.ReadFile("testdata/laravel/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct {
		Views blade.MapViews
		Want  string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(cases)) {
		t.Run(name, func(t *testing.T) {
			env := blade.Env{
				Now: blade.DateFromTime(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)),
				Shared: blade.Scope{
					"errors": blade.ErrorBag(map[string][]string{"title": {"The title is required."}}),
					"plain":  blade.ObjectVal(&plain{}),
					"markup": blade.HTMLVal(`<b title="x">&amp;</b>`),
				},
			}
			got, err := blade.NewRenderer(cases[name].Views, env).Render("main", nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := cases[name].Want; got != want {
				t.Errorf("\n--- got\n%q\n--- Laravel\n%q", got, want)
			}
		})
	}
}
