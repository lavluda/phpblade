package blade_test

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	blade "github.com/lavluda/phpblade"
)

func TestOnce(t *testing.T) {
	views := blade.MapViews{
		"main": `@include('card')@include('card')@include('other')|@stack('js')`,
		"card": `@pushOnce('js')<card>@endPushOnce
@once<style>@endonce
@prependOnce('js', 'lib')<lib>@endPrependOnce
c.`,
		"other": `@pushOnce('js', 'lib')<again>@endpushOnce
@once('lib')<never>@endonce
o.`,
	}
	got := render(t, blade.Env{}, views, nil)
	if want := "<style>c.c.o.|<lib><card>"; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestUseStatements(t *testing.T) {
	size := func([]blade.Val) (blade.Val, error) { return blade.StrVal("big"), nil }
	full := func([]blade.Val) (blade.Val, error) { return blade.StrVal("full"), nil }
	env := blade.Env{
		Statics:   map[string]blade.Func{"Size::first": size, `Demo\Enums\Tone::first`: full},
		Constants: map[string]blade.Val{"Size::MAX": blade.IntVal(9)},
	}
	views := blade.MapViews{
		"main": "@php\n    use Demo\\Enums\\Size;\n    use Demo\\Enums\\Tone as Mood, Demo\\Other;\n@endphp\n" +
			`{{ Size::first() }} {{ Mood::first() }} {{ Size::MAX }} {{ Mood::class }} @include('part')`,
		"part": `{{ Mood::class }}`,
	}
	got := render(t, env, views, nil)
	if want := `big full 9 Demo\Enums\Tone Mood`; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestGuardedHelpers(t *testing.T) {
	env := blade.Env{Functions: map[string]blade.Func{
		"shade": func([]blade.Val) (blade.Val, error) { return blade.StrVal("#123"), nil },
	}}
	helpers := `@php
    // A helper the view brings along: it's not run.
    if (! function_exists('shade')) {
        function shade(?string $name): string
        {
            return match ($name) { 'ink' => '}', default => "{" };
        }
    }
    /* another } */
    if (!function_exists("twice")) { function twice($n) { if ($n) { return $n * 2; } return 0; } }
    $after = 'kept';
@endphp
`
	check(t, env, nil, map[string]string{
		helpers + `{{ shade('ink') }} {{ $after }}`:                                                          "#123 kept",
		`{{ function_exists('shade') }}|{{ function_exists('trim') }}|{{ function_exists('nope') ? 1 : 0 }}`: "1|1|0",
	})
	// A guard that does more than declare the function is not skipped.
	_, err := blade.Compile(`@php if (! function_exists('f')) { function f() {} $x = 1; } @endphp`)
	if err == nil {
		t.Fatal("expected an error")
	}
	// A helper the program did not provide fails when it is called.
	_, err = blade.NewRenderer(blade.MapViews{"main": helpers + `{{ twice(2) }}`}, env).Render("main", nil)
	if err == nil || !strings.Contains(err.Error(), "undefined function twice") {
		t.Fatalf("got %v", err)
	}
}

func TestDestructuring(t *testing.T) {
	check(t, blade.Env{}, nil, map[string]string{
		"@foreach ([\n ['oak', 'Oak', 3],\n ['elm', 'Elm', 4],\n] as [$id, $label, $age])\n{{ $id }}={{ $label }}:{{ $age }};@endforeach": "oak=Oak:3;elm=Elm:4;",
		`@foreach([[1, 2, 3]] as [, $b, $c]){{ $b }}{{ $c }}@endforeach`:                                                                  "23",
		`@foreach(['x' => ['n' => 5]] as $key => ['n' => $n]){{ $key }}{{ $n }}@endforeach`:                                               "x5",
		`@forelse([[1, 2]] as list($a, $b)){{ $a + $b }}@empty none @endforelse`:                                                          "3",
	})
	_, err := blade.NewRenderer(blade.MapViews{"main": `@foreach([[1]] as [$a, $b])@endforeach`}, blade.Env{}).Render("main", nil)
	if err == nil || !strings.Contains(err.Error(), "Undefined array key 1") {
		t.Fatalf("got %v", err)
	}
}

func TestCarbon(t *testing.T) {
	// The clock of these tests is 2026-06-15 12:00:00 UTC.
	check(t, blade.Env{}, blade.Scope{"empty": blade.NullVal()}, map[string]string{
		`{{ Carbon::parse(1700000000)->format('Y-m-d H:i:s') }}`:                                           "2023-11-14 22:13:20",
		`{{ Carbon::parse('@1700000000')->toDateString() }}`:                                               "2023-11-14",
		`{{ Carbon::parse(0)->toDateString() }}`:                                                           "1970-01-01",
		`{{ Carbon::parse($empty)->toDateString() }}`:                                                      "2026-06-15",
		`{{ Carbon::parse()->toDateString() }}`:                                                            "2026-06-15",
		`{{ Carbon::parse('2026-06-15 11:00:00')->diffForHumans() }}`:                                      "1 hour ago",
		`{{ Carbon::parse('2026-06-17 12:00:00')->diffForHumans() }}`:                                      "2 days from now",
		`{{ Carbon::parse('2026-05-18 12:00:00')->diffForHumans() }}`:                                      "4 weeks ago",
		`{{ Carbon::parse('2026-03-15 12:00:00')->diffForHumans() }}`:                                      "3 months ago",
		`{{ Carbon::now()->diffForHumans() }}`:                                                             "0 seconds ago",
		`{{ Carbon::parse('2025-06-15')->diffForHumans(Carbon::parse('2026-06-15')) }}`:                    "1 year before",
		`{{ basename('/a/b/photo.png') }}|{{ basename('/a/b/photo.png', '.png') }}|{{ basename('dir/') }}`: "photo.png|photo|dir",
		`{!! addslashes('it\'s "q" \\') !!}`:                                                               `it\'s \"q\" \\`,
	})
}

// In PHP these change a collection that this package cannot reach.
func TestPushThatWouldBeLostIsAnError(t *testing.T) {
	fixed := blade.Scope{"fixed": blade.ObjectVal(holder{})}
	for source, message := range map[string]string{
		`@php $g = collect([collect()]); $g->first()->push(1); @endphp`:                              "push() cannot change this value",
		`@php $g = ['a' => collect()]; true && data_get($g, 'a')->push(1)->push(2); @endphp`:         "push() cannot change this value",
		`@php $c = collect(); collect([1])->each(function ($r) use ($c) { $c->push($r); }); @endphp`: "cannot change $c outside it",
		`@php $c = collect([1]); collect([1])->each(fn ($r) => $c->push($r)); @endphp`:               "cannot change $c outside it",
		`@php $fixed->items->push(1); @endphp`:                                                       `Attempt to assign property "items"`,
		`@php $none[0]->push(1); @endphp`:                                                            "Undefined variable $none",
	} {
		out, err := blade.NewRenderer(blade.MapViews{"main": source}, blade.Env{}).Render("main", fixed)
		if err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("%s\n got %q, %v\nwant an error with %q", source, out, err, message)
		}
	}
}

// holder is an object whose properties a template cannot assign.
type holder struct{}

func (holder) Property(string) (blade.Val, bool) { return blade.ValFromAny([]any{}), true }

func TestPushLeavesOtherValues(t *testing.T) {
	record := &blade.Record{Properties: map[string]blade.Val{"items": blade.ValFromAny([]any{1})}}
	data := pets()
	data["record"] = blade.ObjectVal(record)
	check(t, blade.Env{}, data, map[string]string{
		`@php $pets->push(1); $record->items->push(2); @endphp{{ $pets->count() }} {{ $record->items->implode(',') }}`: "3 1,2",
		// Both copies start from the same storage.
		`@php $a = collect([1]); $a->push(2); $b = $a; $a->push(3); $b->push(4); @endphp{{ $a->implode(',') }} {{ $b->implode(',') }}`: "1,2,3 1,2,4",
		`{{ $empty?->$unknown() }}|`:                    "|",
		`{{ collect([1])->push(2)->push(3)->count() }}`: "3",
	})
	if n := len(data["pets"].Array); n != 2 {
		t.Errorf("the data of the program has %d pets, want 2", n)
	}
}

// Copying the collection for every push takes minutes here.
func TestPushInALoopIsLinear(t *testing.T) {
	start := time.Now()
	check(t, blade.Env{}, nil, map[string]string{
		`@php $c = collect(); for ($i = 0; $i < 99000; $i++) { $c->push($i); } @endphp{{ $c->count() }} {{ $c->last() }}`: "99000 98999",
	})
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("99,000 pushes took %v", took)
	}
}

// Run with -race: parallel renders may share everything but objects.
func TestSharedDataStaysUnchanged(t *testing.T) {
	var built blade.Val // by push(), so it has room for more
	keep := blade.Env{Functions: map[string]blade.Func{"keep": func(args []blade.Val) (blade.Val, error) {
		built = args[0]
		return blade.NullVal(), nil
	}}}
	render(t, keep, blade.MapViews{"main": `@php $c = collect([1]); $c->push(2); $c->push(3); keep($c); @endphp`}, nil)

	data := blade.Scope{
		"plain":  blade.ValFromAny([]any{1, 2, 3}),
		"built":  built,
		"nested": blade.ArrayVal([]blade.Entry{{Key: blade.KeyFromName("in"), Val: built}}),
	}
	env := blade.Env{Shared: blade.Scope{"shared": built}}
	change := `@php foreach ([1, 2] as $x) { $plain->push($n); $built->push($n); $nested['in']->push($n); $shared->push($n); } $plain[0] = $n; $built[0] = $n; @endphp`
	show := `{{ $plain->implode(',') }} {{ $built->implode(',') }} {{ $nested['in']->implode(',') }} {{ $shared->implode(',') }}`

	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			own := blade.Scope{"n": blade.IntVal(int64(i))}
			for name, v := range data {
				own[name] = v
			}
			got, err := blade.NewRenderer(blade.MapViews{"main": change + show}, env).Render("main", own)
			want := strings.ReplaceAll("N,2,3,N,N N,2,3,N,N 1,2,3,N,N 1,2,3,N,N", "N", strconv.Itoa(i))
			if err != nil || got != want {
				t.Errorf("got %q, %v, want %q", got, err, want)
			}
		}()
	}
	wg.Wait()
	check(t, env, data, map[string]string{show: "1,2,3 1,2,3 1,2,3 1,2,3"})
}
