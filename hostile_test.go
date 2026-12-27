package blade_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	blade "github.com/lavluda/phpblade"
)

// fails checks that a template gives an error with this text, not a wrong result.
func fails(t *testing.T, source, message string) {
	t.Helper()
	views := blade.MapViews{"main": source, "components.a": "{{ $slot }}"}
	out, err := blade.NewRenderer(views, blade.Env{}).Render("main", pets())
	if err == nil || !strings.Contains(err.Error(), message) {
		t.Errorf("%.80s\n got %.80q, %v\nwant an error with %q", source, out, err, message)
	}
}

// A stack overflow would end the process: recover does not catch it.
func TestDeepNestingIsAnError(t *testing.T) {
	const n = 200000
	for _, part := range []string{"(", "[", "!", "- ", "(int) ", "fn () => ", "f(", "1 . ", "1 ?? ", "$a = ", "1 ? 1 : ", "$a["} {
		fails(t, "{{ "+strings.Repeat(part, n)+"1 }}", "nested too deeply")
	}
	fails(t, `{{ "`+strings.Repeat("$who", n)+`" }}`, "nested too deeply")
	fails(t, "{{ $a"+strings.Repeat("->b", n)+" }}", "nested too deeply")
	fails(t, "@php "+strings.Repeat("{", n)+" @endphp", "nested too deeply")
	fails(t, "@php "+strings.Repeat("if (1) ", n)+" @endphp", "nested too deeply")
	fails(t, strings.Repeat("@if(1) ", n), "nested too deeply")
	fails(t, strings.Repeat("<x-a>", n), "nested too deeply")
}

func TestHugeArgumentsDoNotPanic(t *testing.T) {
	const huge = "9223372036854775807"
	check(t, blade.Env{}, pets(), map[string]string{
		`{{ substr('abc', 1, ` + huge + `) }}{{ mb_substr('abc', -2, ` + huge + `) }}`: "bcbc",
		`{{ $pets->slice(1, ` + huge + `)->count() }}`:                                 "1",
		`{{ Str::camel("\xff b") }}{{ Str::limit("\xff\xff", 1) }}`:                    "\ufffdB\ufffd...",
	})
	fails(t, `{{ str_repeat('abcd', 4611686018427387904) }}`, "invalid arguments")
	fails(t, `{{ sprintf('%`+huge+`d', 1) }}`, "too large")
	fails(t, `{{ sprintf('%.`+huge+`f', 1) }}`, "too large")
	fails(t, `{{ number_format(1, `+huge+`) }}`, "not supported")
}

// What this package does not know must not be ignored, as the output would be wrong.
func TestUnknownArgumentsAreErrors(t *testing.T) {
	for source, message := range map[string]string{
		`{{ now('Nope/Nope') }}`:                 "bad timezone",
		`{{ strpos('abc', 'a', 9) }}`:            "must be contained",
		`{{ collect([2, 1])->sort(2) }}`:         "sort flags are not supported",
		`{{ collect([2, 1])->sortBy('a', 1) }}`:  "sort flags are not supported",
		`{{ json_encode([[1]], 0, 1) }}`:         "maximum stack depth",
		`{{ preg_replace('/a b/x', '', 'ab') }}`: "modifier 'x'",
		`{{ preg_replace('/a/A', '', 'aba') }}`:  "modifier 'A'",
		`{{ implode(',', null) }}`:               "must be of type array",
		`{{ 'abc'[3] }}`:                         "Uninitialized string offset 3",
		`{{ 089 }}`:                              "Invalid numeric literal",
		`@foreach([1] as $a)@foreach([1] as $b)@break(2) @endforeach @endforeach`: "@break(2) is not supported",
	} {
		fails(t, source, message)
	}
}

// PHP reads these dates and this package does not: false would print 1970.
func TestDatesThatOnlyPHPReadsAreErrors(t *testing.T) {
	for _, text := range []string{"1/2/2024", "Jan 5 2024", "5 I", "1234", "12.01.2024", "5 January", "+1 day", "tomorrow", "next monday", "10am", "2024W05", "20240105", "0000-00-00", "2024-02-30", "99999999", "a few", "Europe/Paris"} {
		fails(t, `{{ strtotime('`+text+`') }}`, "Could not parse '"+text)
	}
}

type french struct{}

func (french) Translate(string) string                      { return "oui" }
func (french) TranslateArgs(string, ...any) (string, error) { return "oui", nil }

// The program has one Translator, so another locale than Laravel's default may be wrong.
func TestLocaleArgument(t *testing.T) {
	check(t, blade.Env{Translate: french{}}, nil, map[string]string{`{{ __('yes', [], 'en') }}{{ __('yes', [], null) }}`: "ouioui"})
	for _, source := range []string{`{{ __('yes', [], 'fr') }}`, `{{ trans_choice('yes', 1, [], 'fr') }}`} {
		_, err := blade.NewRenderer(blade.MapViews{"main": source}, blade.Env{Translate: french{}}).Render("main", nil)
		if err == nil || !strings.Contains(err.Error(), "is not supported") {
			t.Errorf("%s: %v", source, err)
		}
	}
}

// 1,000,000 levels, each of them cheap to make, overflow the stack of whatever recurses.
func TestDeepValuesAreErrors(t *testing.T) {
	loop := func(step string) string {
		return ` @php for ($i = 0; $i < 10; $i++) { for ($j = 0; $j < 99999; $j++) { ` + step + ` } } @endphp`
	}
	for _, step := range []string{
		`$a = [$a];`, `$a = collect([$a])->chunk(1);`, `$a = ['k' => $a];`, `$f = $a; $a = fn () => $f;`, `$b[0] = $a; $a = $b;`,
	} {
		fails(t, `@php $a = []; $b = []; @endphp`+loop(step)+`{{ $a == $a }}`, "nested too deeply")
	}
	views := blade.MapViews{"main": "<x-a />", "components.a": "@php $a = 1; @endphp" + loop(`$a = $attributes->prepends($a);`)}
	if _, err := blade.NewRenderer(views, blade.Env{}).Render("main", nil); err == nil || !strings.Contains(err.Error(), "nested too deeply") {
		t.Errorf("prepends: %v", err)
	}

	// What stays below the limit works everywhere that recurses.
	const deep = `@php $a = []; $b = []; for ($i = 0; $i < 9000; $i++) { $a = [$a]; $b = [$b]; } @endphp`
	check(t, blade.Env{}, nil, map[string]string{
		deep + `{{ $a == $b ? 1 : 0 }}{{ $a === $b ? 1 : 0 }}{{ $a <=> $b }}{{ count($a, 1) }}`:                                            "1109000",
		deep + `{{ collect([$a])->flatten()->count() }}{{ collect([$a, $b])->unique()->count() }}{{ collect([$a, $b])->sort()->count() }}`: "012",
	})
	fails(t, deep+`{{ json_encode($a) }}`, "maximum stack depth")
}

// The limits of the parser and of what is evaluated must not multiply.
func TestNestingAndChainsShareOneLimit(t *testing.T) {
	fails(t, "{{ "+strings.Repeat("(", 330)+"1"+strings.Repeat(strings.Repeat("+1", 500)+")", 330)+" }}", "nested too deeply")
	fails(t, strings.Repeat("@if(1) ", 900)+"{{ 1"+strings.Repeat("+1", 60000)+" }}"+strings.Repeat(" @endif", 900), "nested too deeply")
	fails(t, "{{ $a"+strings.Repeat("[0]", 60000)+" ?? 1 }}", "nested too deeply")
	fails(t, "@php $a"+strings.Repeat("[0]", 60000)+" = 1; @endphp", "nested too deeply")
	check(t, blade.Env{}, nil, map[string]string{
		"{{ 1" + strings.Repeat("+1", 9000) + " }}":                                 "9001",
		"{{ " + strings.Repeat("(", 4500) + "1" + strings.Repeat(")", 4500) + " }}": "1",
	})
	// Views, blocks and expressions together, and a view that is compiled deep in them.
	views := blade.MapViews{"main": strings.Repeat("@if(1) ", 900) + `@include('main')` + strings.Repeat(" @endif", 900)}
	if _, err := blade.NewRenderer(views, blade.Env{}).Render("main", nil); err == nil || !strings.Contains(err.Error(), "nested too deeply") {
		t.Errorf("includes: %v", err)
	}
	loops := strings.Repeat("@foreach([1] as $x) ", 780)
	views = blade.MapViews{
		"main": loops + "@if($n < 60) @include('main', ['n' => $n + 1]) @else @include('deep') @endif" + strings.Repeat(" @endforeach", 780),
		"deep": strings.Repeat("@if(1) ", 9900) + strings.Repeat(" @endif", 9900),
	}
	if _, err := blade.NewRenderer(views, blade.Env{}).Render("main", blade.Scope{"n": blade.IntVal(0)}); err == nil || !strings.Contains(err.Error(), "nested too deeply") {
		t.Errorf("deep view: %v", err)
	}
}

// Building or comparing an array with keys must not take quadratic time.
func TestLargeArraysAreFast(t *testing.T) {
	const n = 100000
	var forward, backward strings.Builder
	for i := range n {
		fmt.Fprintf(&forward, "'k%d'=>1,", i)
		fmt.Fprintf(&backward, "'k%d'=>1,", n-1-i)
	}
	start := time.Now()
	check(t, blade.Env{}, nil, map[string]string{
		"@php $a = [" + forward.String() + "]; $b = [" + backward.String() + "]; @endphp{{ count($a) }} {{ $a == $b ? 1 : 0 }}": "100000 1",
	})
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}

// The templates from the Laravel tests, cut off or with one character less.
func TestBrokenTemplatesDoNotPanic(t *testing.T) {
	data, err := os.ReadFile("testdata/laravel/expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct{ Views blade.MapViews }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		main := c.Views["main"]
		for i := 0; i < len(main); i += 3 {
			for _, source := range []string{main[:i], main[:i] + main[i+1:]} {
				c.Views["main"] = source
				_, _ = blade.NewRenderer(c.Views, blade.Env{}).Render("main", pets())
			}
		}
	}
}

func TestLongRunsInDatesAreFast(t *testing.T) {
	templates := map[string]string{}
	for _, separator := range []string{" ", "\t", ".", ", ", "-"} {
		text := "2024-01-01" + strings.Repeat(separator, 20_000) + "foo!"
		templates["{{ strtotime('"+text+"') ? 1 : 0 }}"] = "0"
	}
	start := time.Now()
	check(t, blade.Env{}, nil, templates)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
}
