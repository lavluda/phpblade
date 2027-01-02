<?php
// Templates rendered by both Laravel (generate.php) and this library.
// Each case is a set of views; "main" is rendered.

return [
'component attributes' => [
'main' => <<<'B'
@php $label = 'Tom & "Jerry"'; $count = 3; @endphp
<x-box class="wide" id="a1" :title="$label" :count="$count" disabled>Body</x-box>
<x-box :$label ::class="{ on: open }" style="color: red" data-x="{{ $label }}" />
B,
'components.box' => <<<'B'
<div {{ $attributes->merge(['class' => 'box', 'style' => 'margin: 0', 'role' => 'note & more']) }}>{{ $slot }}</div>
B,
],
'component variables and bag methods' => [
'main' => <<<'B'
<x-box type="warning" wire:model="name" x-data data-id="7" :open="true" :closed="false" :missing="null" />
B,
'components.box' => <<<'B'
<p {{ $attributes }}></p>
<p {{ $attributes->only(['type', 'data-id']) }}></p>
<p {{ $attributes->except(['type', 'x-data']) }}></p>
<p {{ $attributes->whereStartsWith('wire:') }}></p>
<p {{ $attributes->whereDoesntStartWith('data-') }}></p>
<p {{ $attributes->filter(fn ($value, $key) => $key == 'type') }}></p>
{{ $attributes->get('type') }} {{ $attributes->get('nope', 'none') }} @if($attributes->has('type'))has @endif
{{ $type }} {{ $attributes['data-id'] }} {{ $attributes['nope'] ?? 'dflt' }}
<p {{ $attributes->class(['active' => $open, 'hidden' => $closed, 'p-1']) }}></p>
<p {{ $attributes(['class' => 'invoked']) }}></p>
B,
],
'props' => [
'main' => <<<'B'
<x-alert type="error" message="Saved" class="mb-4" dismiss-label="Close" />
<x-alert :message="'<b>'" />
B,
'components.alert' => <<<'B'
@props(['type' => 'info', 'message', 'dismissLabel' => 'OK'])
<div {{ $attributes->merge(['class' => 'alert alert-'.$type]) }}>{{ $message }} <button>{{ $dismissLabel }}</button></div>
@php echo isset($class) ? 'class is set' : 'class is not set'; @endphp
B,
],
'named slots' => [
'main' => <<<'B'
@php $heading = 'Dynamic'; @endphp
<x-card>
    <x-slot name="title">Named <b>title</b></x-slot>
    <x-slot:footer class="muted" :data-n="1 + 1">
        Footer text
    </x-slot>
    <x-slot:side-bar>Side</x-slot:side-bar>
    Default {{ $heading }}
</x-card>
<x-card><!-- only a comment --></x-card>
B,
'components.card' => <<<'B'
<div class="card">
@isset($title)<h1>{{ $title }}</h1>@endisset
<main>{{ $slot }}</main>
@if(isset($footer))<footer {{ $footer->attributes->class(['foot']) }}>{{ $footer }}</footer>@endif
{{ $sideBar ?? 'no side' }}
<p>{{ $slot->isEmpty() ? 'empty' : 'filled' }} {{ $slot->isNotEmpty() ? 'y' : 'n' }} {{ $slot->hasActualContent() ? 'actual' : 'none' }}</p>
</div>
B,
],
'aware and nested components' => [
'main' => <<<'B'
<x-menu color="purple"><x-menu.item>One</x-menu.item><x-menu.item color="red">Two</x-menu.item></x-menu>
<x-menu><x-menu.item>Three</x-menu.item></x-menu>
B,
'components.menu.index' => <<<'B'
@props(['color' => 'gray'])
<ul {{ $attributes->merge(['class' => 'bg-'.$color]) }}>{{ $slot }}</ul>
B,
'components.menu.item' => <<<'B'
@aware(['color' => 'gray'])
<li {{ $attributes->merge(['class' => 'text-'.$color]) }}>{{ $slot }}</li>
B,
],
'forwarding, dynamic and folder components' => [
'main' => <<<'B'
<x-outer class="a" size="lg" />
@php $which = 'forms.input'; @endphp
<x-dynamic-component :component="$which" name="email" class="mt-2" />
<x-card />
<x-forms.input @class(['x', 'y' => false, 'z' => true]) @style(['color: red', 'display: none' => false]) />
B,
'components.outer' => <<<'B'
<x-inner {{ $attributes->merge(['class' => 'b']) }} />
B,
'components.inner' => <<<'B'
<i {{ $attributes->merge(['class' => 'c']) }}>{{ $size }}</i>
B,
'components.forms.input' => <<<'B'
<input {{ $attributes }}>
B,
'components.card.card' => <<<'B'
<section>card</section>
B,
],
'whitespace around components and slots' => [
'main' => <<<'B'
a<x-w />
b <x-w></x-w> c
<x-w>
    first
    <x-slot:note>note</x-slot:note>
    second<x-slot name="other">o</x-slot>
    third
</x-w>
d
B,
'components.w' => <<<'B'
[{{ $slot }}|{{ $note ?? '' }}|{{ $other ?? '' }}]
B,
],
'comments' => [
'main' => <<<'B'
<ul>
    {{-- a comment on its own line --}}
    @if(true) {{-- after a directive --}}
    <li>a</li>{{-- inline --}}
    @endif{{-- touching --}}
    <x-w {{-- inside a tag --}} />
    @php
        $x = '{{-- kept in php --}}';
    @endphp
    {{ $x }}
    @verbatim{{-- kept verbatim --}}@endverbatim
</ul>
B,
'components.w' => <<<'B'
<li>w</li>
B,
],
'component directive' => [
'main' => <<<'B'
@php $outside = 'x'; @endphp
@component('panel', ['kind' => 'danger'])
    @slot('title')
        Careful
    @endslot
    @slot('note', 'a <note>')
    Something went <i>wrong</i>.
@endcomponent
B,
'panel' => <<<'B'
<div class="{{ $kind }}"><h2>{{ $title }}</h2>{{ $slot }} {{ $note }} {{ isset($outside) ? 'sees outside' : 'isolated' }}</div>
B,
],
'switch while each' => [
'main' => <<<'B'
@foreach([1, 2, 3, 'x'] as $n)
@switch($n)
    @case(1)
        one
        @break
    @case(2)
    @case(3)
        few
        @break
    @default
        other
@endswitch
@endforeach
@php $i = 0; @endphp
@while($i < 3)
{{ $i++ }}
@endwhile
@each('row', ['a' => 'A', 'b' => 'B'], 'item', 'none')
@each('row', [], 'item', 'none')
@each('row', [], 'item', 'raw|Nothing <here>')
B,
'row' => <<<'B'
<li>{{ $key }}={{ $item }}</li>
B,
'none' => <<<'B'
<li>empty</li>
B,
],
'includes' => [
'main' => <<<'B'
@php $who = 'parent'; @endphp
@includeFirst(['missing', 'part'], ['extra' => 1])
@includeIsolated('part', ['extra' => 2])
B,
'part' => <<<'B'
<p>{{ $extra }} {{ $who ?? 'nobody' }}</p>
B,
],
'errors, environment and attributes' => [
'main' => <<<'B'
@error('title') <span>{{ $message }}</span> @enderror
@error('body') bad @else fine @enderror
@error('title', 'login') bad @else no login errors @enderror
@production live @endproduction
@env('local') local @elseenv('production') prod @else other @endenv
@env(['staging', 'production']) listed @endenv
<p @style(['color: red', 'font-weight: bold' => true, 'x: y' => false])></p>
<p x="@bool(1 > 0)" y="@bool(0)"></p>
B,
],
'stacks and sections' => [
'main' => <<<'B'
@extends('layout')
@section('title', 'Hi')
@section('blank')
@endsection
@section('side')
side content
@endsection
@pushIf(true, 'js')
<script>a</script>
@endPushIf
@pushIf(false, 'js')
<script>b</script>
@elsePushIf(false, 'js')
<script>c</script>
@elsePush('js')
<script>d</script>
@endPushIf
B,
'layout' => <<<'B'
@hasSection('title') <h1>@yield('title')</h1> @endif
@hasSection('blank') blank has content @else blank is empty @endif
@sectionMissing('nav') default nav @endif
@hasStack('js') has scripts @endif
@hasStack('css') has css @else no css @endif
@fragment('list')
<ul></ul>
@endfragment
@stack('js')
B,
],
'translation' => [
'main' => <<<'B'
{{ __('Hello :name, you are :Name and :NAME', ['name' => 'ada']) }}
{{ trans_choice('{0} No apples|{1} One apple|[2,*] :count apples', 0) }}
{{ trans_choice('{0} No apples|{1} One apple|[2,*] :count apples', 1) }}
{{ trans_choice('{0} No apples|{1} One apple|[2,*] :count apples', 7) }}
{{ trans_choice('one file|many files', 1) }} / {{ trans_choice('one file|:count files', 4) }}
@choice('[1,19] some by :who|[20,*] lots by :who', 25, ['who' => 'Bo'])
@lang('Welcome, :name', ['name' => '<x>'])
B,
],
'js' => [
'main' => <<<'B'
@php $data = ['a' => '<b>', 'q' => "it's \"x\" & y", 'n' => 1.5]; @endphp
<script>
let a = @js($data);
let b = {{ Js::from('plain <text>') }};
let c = @js([]), d = @js(true), e = @js(null), f = @js(3), g = {{ Illuminate\Support\Js::from([1, 2]) }};
</script>
B,
],
'use and strings' => [
'main' => <<<'B'
@use('Illuminate\Support\Str')
@use('Illuminate\Support\Arr', 'A')
{{ Str::camel('foo_bar-baz qux') }} {{ Str::studly('foo_bar') }} {{ Str::kebab('fooBarBaz') }} {{ Str::snake('FooBar Baz') }} {{ Str::title('a NICE title') }}
{{ implode(',', A::wrap('x')) }} {{ count(A::wrap(null)) }} {{ A::get(['a' => ['b' => 'c']], 'a.b') }} {{ A::toCssClasses(['p', 'q' => false, 'r' => true]) }}
{{ data_get(['u' => ['name' => 'Ada']], 'u.name') }} {{ data_get([], 'x', 'fallback') }}
{{ blank('  ') ? 'blank' : 'filled' }} {{ filled(0) ? 'filled' : 'blank' }} {{ optional(null)->name ?? 'none' }}
B,
],
'php control structures' => [
'main' => <<<'B'
@php
    $out = [];
    foreach (['a' => 1, 'b' => 2, 'c' => 3] as $k => $v) {
        if ($v == 2) {
            continue;
        } elseif ($v > 2) {
            $out[] = strtoupper($k);
        } else {
            $out[$k] = $v;
        }
    }
    for ($i = 0, $total = 0; $i < 5; $i++) $total += $i;
    while (true) { $total++; if ($total >= 15) break; }
    switch ($total) { case 15: $word = 'fifteen'; break; default: $word = 'other'; }
    if ($total > 1):
        $alt = 'yes';
    else:
        $alt = 'no';
    endif;
    $nested = [];
    $nested['x']['y'] = 'z';
    $nested['x']['list'][] = 1;
    $nested['x']['list'][] = 2;
    $nested['x']['n'] ??= 5;
    unset($nested['x']['y']);
    [$first, , $third] = [1, 2, 3];
    ['k' => $keyed] = ['k' => 'K'];
    $spread = [0, ...[1, 2], 'z' => 9];
    $var = 'dynamic'; $$var = 'made'; $field = 'name'; $row = (object) ['name' => 'Row'];
    $counter = ['n' => 0]; $counter['n']++;
@endphp
{{ implode(' ', array_keys($out)) }} {{ $total }} {{ $word }} {{ $alt }}
{{ json_encode($nested) }} {{ $first }}{{ $third }}{{ $keyed }} {{ json_encode($spread) }}
{{ $dynamic }} {{ ${'dyn'.'amic'} }} {{ $row->$field }} {{ $row->{'na'.'me'} }} {{ $counter['n'] }}
{{ @$nothing['here'] }}
B,
],
'closures and match' => [
'main' => <<<'B'
@php
    $suffix = '!';
    $shout = fn (string $s) => strtoupper($s).$suffix;
    $join = function ($sep = '-', ...$parts) use ($suffix): string {
        $out = '';
        foreach ($parts as $i => $part) { $out .= ($i ? $sep : '').$part; }
        return $out.$suffix;
    };
    $kind = fn ($n) => match (true) { $n < 0 => 'negative', $n === 0 => 'zero', default => 'positive' };
    $code = match ('b') { 'a', 'b' => 1, 'c' => 2 };
@endphp
{{ $shout('hi') }} {{ $join('+', 'a', 'b') }} {{ $join() }} {{ $kind(-1) }} {{ $kind(0) }} {{ $kind(5) }} {{ $code }}
{{ implode(',', array_map(fn ($x) => $x * 2, [1, 2, 3])) }} {{ implode(',', array_filter([0, 1, '', 2])) }} {{ implode(',', array_filter([1, 2, 3, 4], fn ($x) => $x % 2 == 0)) }}
{{ new Illuminate\Support\HtmlString('<em>raw</em>') }}
B,
],
'collections' => [
'main' => <<<'B'
@php
    $users = collect([
        ['name' => 'Cy', 'age' => 30, 'team' => 'red', 'active' => true],
        ['name' => 'Al', 'age' => 25, 'team' => 'blue', 'active' => false],
        ['name' => 'Bo', 'age' => 41, 'team' => 'red', 'active' => true],
    ]);
@endphp
{{ $users->count() }} {{ $users->sum('age') }} {{ $users->max('age') }} {{ $users->min('age') }} {{ $users->avg('age') }}
{{ $users->pluck('name')->join(', ', ' and ') }}
{{ $users->sortBy('name')->pluck('name')->implode(',') }} {{ $users->sortByDesc('age')->first()['name'] }}
{{ $users->where('team', 'red')->count() }} {{ $users->where('age', '>', 26)->pluck('name')->implode(',') }} {{ $users->firstWhere('name', 'Al')['age'] }}
{{ $users->filter(fn ($u) => $u['active'])->map(fn ($u) => strtoupper($u['name']))->values()->implode('|') }}
{{ $users->reject(fn ($u) => $u['active'])->count() }} {{ $users->map(fn ($u) => $u['age'] + 1)->implode(',') }}
@foreach($users->groupBy('team') as $team => $members){{ $team }}:{{ $members->count() }};@endforeach
{{ $users->keyBy('name')->keys()->implode(',') }} {{ $users->pluck('team')->unique()->implode(',') }}
{{ $users->pluck('name')->reverse()->implode(',') }} {{ $users->take(2)->count() }} {{ $users->take(-1)->first()['name'] }} {{ $users->skip(1)->count() }}
{{ $users->contains('name', 'Bo') ? 'yes' : 'no' }} {{ $users->pluck('age')->contains(25) ? 'yes' : 'no' }} {{ $users->contains(fn ($u) => $u['age'] > 99) ? 'yes' : 'no' }}
@foreach($users->pluck('name')->chunk(2) as $chunk)[{{ $chunk->implode(' ') }}]@endforeach
{{ collect([3, 1, 2])->sort()->values()->implode('') }} {{ collect(['a' => 1])->merge(['b' => 2])->keys()->implode('') }}
{{ collect([1, 2])->first(fn ($n) => $n > 1) }} {{ collect([])->first() ?? 'none' }} {{ collect([1, 2, 3])->last() }}
{{ collect(['a' => 1, 'b' => 2, 'c' => 3])->only(['a', 'c'])->implode(',') }} {{ collect(['a' => 1, 'b' => 2])->except('a')->implode(',') }}
B,
],
    // What an attribute escapes. $plain is a Stringable with `"><i>&amp;'`, $markup an HtmlString with `<b title="x">&amp;</b>`.
    'escape class' => ['main' => '<i @class(["a", "b-$plain" => true, "c\"d" => true, "e&amp;f" => true, e("g&h")])></i><i @class([$plain, $markup])></i><i @class([])></i>'],
    'escape style' => ['main' => '<i @style(["color: $plain", "font-family: \"Fira\"" => true, "a: &quot;b&quot;"])></i><i @style([$markup])></i>'],
    'escape method' => ['main' => '@method("PUT")@method("a\"b&amp;c")@method($plain)@method($markup)@method(null){{ method_field("<") }}'],
    'escape tag class' => ['main' => '<x-o @class(["c&amp;d", $plain]) /><x-o @style([$plain]) />', 'components.o' => '<i {{ $attributes }}>'],
    'escape merge' => ['main' => '<x-o />', 'components.o' => '<i {{ $attributes->merge(["a" => "<\"&amp;", "b" => $plain, "c" => $markup, "d" => 1, "e" => true, "f" => null, "g" => 1.5]) }}>'],
    'escape merge raw' => ['main' => '<x-o class="z" />', 'components.o' => '<i {{ $attributes->merge(["a" => "<&amp;", "b" => $plain, "c" => $markup, "class" => $plain], false) }}>'],
    'escape merge replaced' => ['main' => '<x-o b="1" :c="2" :a="$plain" :d="$markup" />', 'components.o' => '<i {{ $attributes->merge(["a" => $markup, "b" => $plain, "c" => $plain, "d" => $plain]) }}>'],
    'escape merge class' => ['main' => '<x-o class="z" style="y: 1" /><x-o :class="$plain" :style="$plain" /><x-o />', 'components.o' => '<i {{ $attributes->merge(["class" => $plain, "style" => $plain]) }}><i {{ $attributes->merge(["class" => $markup]) }}>'],
    'escape invoke' => ['main' => '<x-o />', 'components.o' => '<i {{ $attributes(["a" => $plain, "class" => $plain]) }}>'],
    'escape prepends' => ['main' => '<x-o a="z" b="z" c="z" /><x-o />', 'components.o' => '<i {{ $attributes->merge(["a" => $attributes->prepends($plain), "b" => $attributes->prepends($markup), "c" => $attributes->prepends("<\"&amp;")]) }}>'],
    'escape prepends raw' => ['main' => '<x-o a="z" b="z" c="z" /><x-o />', 'components.o' => '<i {{ $attributes->merge(["a" => $attributes->prepends($plain), "b" => $attributes->prepends($markup), "c" => $attributes->prepends("<&amp;")], false) }}>'],
    'escape class method' => ['main' => '<x-o class="z" /><x-o />', 'components.o' => '<i {{ $attributes->class([$plain, $markup, "a\"b" => true]) }}><i {{ $attributes->style([$plain, "a: \"b\""]) }}>'],
    'escape passed on' => ['main' => '<x-p :b="$plain" />', 'components.p' => '<x-o {{ $attributes->merge([\'a\' => $plain, \'c\' => $markup, \'class\' => $plain]) }} />', 'components.o' => '<i {{ $attributes->merge(["d" => $plain]) }}>'],
    'escape get' => ['main' => '<x-o />', 'components.o' => '{{ $attributes->merge(["a" => $plain])->get("a") }}|{{ $attributes->merge(["a" => $markup])->get("a") }}'],
    'escape slot' => ['main' => '<x-o><x-slot:s :a="$plain" :b="$markup" class="z">t</x-slot></x-o>', 'components.o' => '<i {{ $s->attributes->merge(["class" => $plain, "c" => $plain]) }}>'],
    'escape dynamic' => ['main' => '<x-dynamic-component component="o" :a="$plain" :b="$markup" :c="1" class="z" />', 'components.o' => '<i {{ $attributes->merge(["class" => $plain, "d" => $plain]) }}>'],
    'escape dynamic text' => ['main' => '<x-dynamic-component component="o" a="{{ \'<\' }}" b="&amp;" c="{!! $plain !!}" />', 'components.o' => '<i {{ $attributes }}>'],
    'escape flags' => ['main' => '<i @checked($plain) @selected("\"") @disabled(0) @readonly("0") @required([1])>'],
    'escape scripts' => ['main' => '<i a="@js("\"<&\'")" b=\'@json("\"<&\'")\' c="{{ Js::from(["\"" => "<"]) }}">'],
    // PHP's own rules for numbers, comparison and strings.
    'php floats' => ['main' => <<<'B'
{{ 10 / 3 }} {{ 0.1 + 0.2 }} {{ 1 / 100000 }} {{ 0.0001 }} {{ 100000000000000.0 }} {{ 123456789012345.0 }} {{ -1 * 0.0 }}
{!! json_encode([10 / 3, 1 / 100000, 123456789012345680000.0, 100000000000000000.0, 1.0]) !!}
B],
    'php integer overflow' => ['main' => <<<'B'
{{ 9223372036854775807 + 1 }} {{ -9223372036854775807 - 2 }} {{ 4611686018427387904 * 2 }} {{ 4611686018427387904 * -2 }} {{ 9223372036854775807 * -1 }}
{{ (-9223372036854775807 - 1) / -1 }} {{ (-9223372036854775807 - 1) % -1 }} {{ abs(-9223372036854775807 - 1) }} {{ -(-9223372036854775807 - 1) }} {{ 9223372036854775808 }}
@php $i = 9223372036854775807; $i++; $j = -9223372036854775807; $j -= 5; @endphp
{{ $i }} {{ $j }}
B],
    'php casts' => ['main' => <<<'B'
{{ (int) '1e3' }} {{ (int) '99999999999999999999' }} {{ (int) '-99999999999999999999' }} {{ (int) (10000000000000000000 * 1.0) }} {{ (int) ' 42abc' }} {{ (float) '1.5abc' }} {{ 012 }} {{ intval('9.99e2') }}
B],
    'php comparison' => ['main' => <<<'B'
{{ json_encode(['1' == '01', '10' == '1e1', ' 1' == '1 ', 'abc' == 0, '1' == ' 1', 'a' == 'A', null == false, '0.0' == '0', '' == null]) }}
{{ json_encode([['a' => 1, 'b' => 2] == ['b' => 2, 'a' => 1], [[1]] == [['1']], [1] == [2], [1, 2] === [1, 2], ['a' => null] == ['b' => null]]) }}
{{ json_encode([9223372036854775807 == 9223372036854775806, 9223372036854775807 > '9223372036854775806', '9223372036854775808' == '9223372036854775809']) }}
{{ json_encode([[1] > 5, [1] > 'x', 5 < [], [1, 2] < [1, 3], [2] > [1, 2], [1, 2] <=> [1, 1], ['a' => 1] < ['b' => 1], ['a' => 1] > ['b' => 1], ['a' => 1] <=> ['b' => 1]]) }}
{{ json_encode([max([1, 2], 9), max('abc', 5), min('10', 9)]) }}
B],
    'php string offsets' => ['main' => <<<'B'
@php $s = 'héllo'; @endphp
{{ $s[0] }}{{ $s[-1] }}{{ 'abc'[1] }}{{ 'abc'['2'] }}{{ $s[9] ?? 'none' }}{{ isset($s[-1]) ? 1 : 0 }}{{ isset($s[-9]) ? 1 : 0 }}{{ strlen($s[1]) }}{{ $s[3] }}
B],
    'php array keys' => ['main' => <<<'B'
{{ json_encode(['a' => 1, 'b' => 2, 'a' => 3]) }} {{ json_encode([true => 'b', '1' => 'c']) }} {{ json_encode([-5 => 'a', 'b']) }} {{ json_encode([5 => 'a', 'b', 2 => 'c', 'd']) }}
@php $a = [-3 => 1]; $a[] = 2; @endphp
{{ json_encode($a) }}
B],
    'php string escapes' => ['main' => <<<'B'
{!! json_encode("\v\e\f\0\101\x41\u{e9}\u{1F600}\q\x") !!} {!! json_encode('\v\101\u{e9}') !!}
@php $a = null; @endphp
[{{ "$a?->b" }}]
B],
    'php string functions' => ['main' => <<<'B'
{{ strtoupper('éa') }} {{ strtolower('ÉA') }} {{ mb_strtoupper('éa') }} {{ lcfirst('Élan') }} {{ lcfirst('ABC') }} {{ ucwords('a-b c', '-') }}
{{ trim('abcxcba', 'a..c') }} {{ json_encode(explode(',', 'a,b,c', 2)) }} {{ json_encode(explode(',', 'a,b,c', -1)) }} {{ json_encode(explode(',', 'a,b', 0)) }}
{!! nl2br("a\nb\r\nc\rd\n\re\n\nf") !!} {!! nl2br("a\nb", false) !!}
{!! htmlspecialchars("\"'&amp;<", ENT_NOQUOTES) !!} {!! htmlspecialchars("\"'&amp;<", ENT_COMPAT) !!} {!! htmlspecialchars("\"'&amp;<", ENT_QUOTES, 'UTF-8', false) !!}
{{ substr('abc', 1, 9223372036854775807) }}
B],
    'php sprintf' => ['main' => <<<'B'
{{ sprintf('%.2f %.0f %.2f %f', 1.005, 0.5, 1234567890123456789, 'x') }} {{ sprintf('%e %.0e %E', 12345.678, 0, 0.00012) }} {{ sprintf('%u', -1) }}
{{ sprintf("[%-05d|%-05.1f|%-'x5s|%'*6d|%08s|%08.2f|%+05d]", 3, 1.5, 'ab', 7, -5, -1.5, 5) }}
B],
    'php rounding' => ['main' => <<<'B'
{{ round(1.005, 2) }} {{ round(5.055, 2) }} {{ round(-2.5) }} {{ round(1234.5678, -2) }} {{ round(0.285, 2) }}
{{ number_format(1.005, 2) }} {{ number_format(1234567890123456789, 2) }} {{ number_format(-1234567, -3) }} {{ number_format(-0.001, 2) }} {{ number_format(0.1, 20) }}
B],
    'php preg_replace' => ['main' => <<<'B'
{{ preg_replace('/(a)(b)?/', '$2|$1|$3|$10|${1}0|\\1|\\\\1|\\$1|$|$a', 'ab') }} {{ preg_replace('/a+/U', '-', 'aa') }}
B],
    'php json date' => ['main' => <<<'B'
{!! json_encode(\Illuminate\Support\Carbon::parse('2024-01-01 10:20:30')) !!}
B],
    'str helpers' => ['main' => <<<'B'
{{ Str::title("WORLD-x élan o'neil x_y") }} {{ Str::ucfirst('élan') }} {{ Str::studly('éa b') }} {{ Str::snake('fooBar', '-') }}
{{ Str::limit('日本語テキスト', 5) }} {{ Str::limit('ab  cd', 3) }} {{ Str::limit('ééé', 3) }}
{{ __(':name :Name :NAME :b :B', ['name' => 'élan', 'b' => 'xy']) }} {{ trans_choice('one|many', -1) }}
B],
    'data_get wildcard' => ['main' => <<<'B'
@php $rows = [['name' => 'Ada', 'tags' => [['t' => 1], ['t' => 2]]], ['name' => 'Bo', 'tags' => [['t' => 3]]]]; @endphp
{{ json_encode(data_get($rows, '*.name')) }} {{ json_encode(data_get($rows, '*.tags.*.t')) }} {{ json_encode(data_get($rows, '*.nope')) }} {{ data_get($rows, 'x.*', 'd') }} {{ data_get($rows, '{last}.name') }}
{{ json_encode(Arr::get($rows, '*.name')) }} {{ Arr::get(['a.b' => 1], 'a.b') }} {{ Arr::get($rows, '1.name') }}
B],
    'collection arguments' => ['main' => <<<'B'
{{ collect([1, '1'])->unique()->count() }}{{ collect([1, '1'])->unique(null, true)->count() }} {{ collect([1, '1'])->search('1', true) }} {{ collect([3, 1, 2])->sort(fn ($a, $b) => $b <=> $a)->implode(',') }} {{ json_encode(collect([1, 2, 3])->slice(1, 9223372036854775807)) }}
B],
    'error bag arguments' => ['main' => <<<'B'
{{ $errors->has('title', 'nope') ? 1 : 0 }}{{ $errors->has('title') ? 1 : 0 }} {!! $errors->first('title', '<b>:message</b>') !!}{!! implode($errors->all('<li>:message</li>')) !!}
B],
    'loop break one' => ['main' => '@foreach([1, 2] as $x)@foreach([1, 2, 3] as $y)@break(1)@endforeach{{ $x }}@endforeach @foreach([1, 2] as $x)@continue(1){{ $x }}@endforeach|'],
    // The closing tag of PHP swallows the line break before the parent view.
    'extends after echo' => ['main' => "@extends('p')\n{{ 5 }}", 'p' => 'hi'],
    'extends after if' => ['main' => "@extends('p')\n@if(1) q @endif", 'p' => 'hi'],
    'extends after component' => ['main' => "@extends('p')\nq\n<x-a />\n", 'p' => 'hi', 'components.a' => 'A'],
    'extends after text' => ['main' => "@extends('p')\n{{ 5 }} z\n", 'p' => 'hi'],
    'extends after class' => ['main' => "@extends('p')\n@class(['a'])", 'p' => 'hi'],
    'strtotime false' => ['main' => <<<'B'
@foreach(['N/A', '-', '  ', '', '15/01/2024', 'none', 'TBD', 'unknown date', '2024-13-01', '2024-02-32', '2023-2024', '12', '2024-01-05', '2024-01-05 10:00'] as $text)
{{ ($ts = strtotime($text)) ? date('Y-m-d H:i', $ts) : 'none' }}
@endforeach
{{ strtotime('2024-01-05', 5) }} {{ strtotime('now', 5) }}
B],
    'sort callbacks' => ['main' => <<<'B'
{{ collect([3, 1, 2])->sort(fn ($a, $b) => $a > $b)->implode(',') }} {{ collect([3, 1, 2])->sort(fn ($a, $b) => $a < $b)->implode(',') }} {{ json_encode(collect([3, 1, 2])->sort(fn ($a, $b) => $a > $b)) }} {{ collect([3, 1, 2])->sort(fn ($a, $b) => false)->implode(',') }}
{{ collect([3, 1, 2])->sort(0)->implode(',') }} {{ collect([3, 1, 2])->sortDesc(0)->implode(',') }} {{ collect([3, 1, 2])->sortBy(fn ($x) => $x > 1)->implode(',') }} {{ collect([3, 1, 2])->sortBy(fn ($x) => $x, 0, true)->implode(',') }} {{ json_encode(collect(['b' => 1, 'c' => 2, 'a' => 3])->sortKeys(0, true)) }}
B],
    'optional arguments' => ['main' => <<<'B'
@php $a = [1, [2, 3], [4, [5]]]; $k = ['b' => 2, 'a' => 1, 'c' => 3]; @endphp
{{ count($a, 0) }} {{ count($a, 1) }} {{ strpos('hello world', 'w', 0) }} {{ strpos('hello', 'l', 3) }} {{ strpos('hello', 'l', -1) }} {{ substr_count('ababab', 'ab', 1) }} {{ substr_count('ababab', 'ab', 0, -1) }}
{{ round(2.5, 0, 1) }} {{ round(2.5, 0, 2) }} {{ round(2.5, 0, 3) }} {{ round(3.5, 0, 3) }} {{ round(2.5, 0, 4) }} {{ round(2.4, 0, 2) }} {{ intval('12', 0) }} {{ intval('0x1A', 16) }} {{ intval('012', 0) }} {{ intval('1A', 16) }} {{ intval(12, 8) }}
{{ json_encode($a, 0, 512) }} {{ json_encode(array_keys([1, 2, '1'], 1)) }} {{ json_encode(array_keys([1, 2, '1'], '1', true)) }} {{ json_encode(array_map(fn ($x, $y) => $x.$y, [1, 2], [3])) }} {{ json_encode(array_map(null, [1, 2], [3])) }}
{{ json_encode(array_filter($k, fn ($key) => $key != 'a', 2)) }} {{ json_encode(array_filter($k, fn ($v, $key) => $v > 1 && $key != 'c', 1)) }} {{ optional(5, fn ($x) => $x + 1) }}{{ optional(null, fn ($x) => 1) }}
{{ json_encode(collect($a)->flatten(1)) }} {{ json_encode(collect($a)->flatten(0)) }} {{ json_encode(Arr::flatten($a, 1)) }} {{ json_encode(collect([1, 2, 3])->chunk(2, true)) }} {{ json_encode(collect([1, 2, 3])->chunk(2, false)) }}
{{ json_encode(collect([['a' => 1], ['a' => 2], ['a' => 1]])->groupBy('a', true)) }} {{ collect([['a' => 1], ['a' => '1']])->whereIn('a', [1], true)->count() }}{{ collect([['a' => 1], ['a' => '1']])->whereNotIn('a', [1], true)->count() }}
{{ now('UTC')->format('Y-m-d H') == now()->format('Y-m-d H') ? 1 : 0 }} {{ (now('Asia/Tokyo')->format('H') - now()->format('H') + 24) % 24 }} {{ today('Asia/Tokyo')->format('H:i') }} {{ \Illuminate\Support\Carbon::parse('2024-07-05 10:00', 'America/New_York')->format('H:i U') }} {{ \Illuminate\Support\Carbon::parse('2024-07-05T10:00:00Z', 'Asia/Tokyo')->format('H:i') }}
{{ __('a', [], 'en') }} {{ __('a', [], 'fr') }} {{ trans_choice('one|many', 2, [], 'en') }} {{ Str::contains('Hello', 'ELL', true) ? 1 : 0 }}
{{ Str::limit('hello world', 3, '...', false) }} {{ Str::limit('hello world foo', 8, '...', true) }} {{ Str::limit('hello world foo', 11, '...', true) }} {{ Js::from(['a' => 'x/y'], 64) }} {{ Js::from([1], 0, 512) }}
{!! htmlspecialchars('it\'s "q"', 11) !!} {!! htmlspecialchars('it\'s "q"', 51) !!} {!! htmlspecialchars('it\'s "q"', 1) !!} {{ preg_replace('/^a/A', 'z', 'aa') }} {{ preg_replace('/ab/x', 'z', 'ab') }}
B],
    'string offsets, markup and signs' => ['main' => <<<'B'
{{ isset('abc'[true]) ? 1 : 0 }}{{ isset('abc'[1.7]) ? 1 : 0 }}{{ isset('abc'[5.5]) ? 1 : 0 }}{{ isset('abc'['1.7']) ? 1 : 0 }} {{ [] < $markup ? 1 : 0 }}{{ $markup < [] ? 1 : 0 }}{{ $markup > [1] ? 1 : 0 }}{{ [] == $markup ? 1 : 0 }}
{{ preg_replace('/(a)(b)/', '[$01][\02][${01}][$00]', 'ab') }} {{ json_encode((float) '-0') }} {{ (float) '-0' }} {{ json_encode([1, 2, 5 => 'a', 'b', 5 => 'c', 'd']) }} {{ json_encode([...[1, 2], ...['a' => 1], ...['a' => 2], 3]) }}
B],
    'odd numbers in text' => ['main' => <<<'B'
@foreach(['-', '-abc', '+', '.', '-0', '-.0', '-5x', '- 5'] as $x){{ (float) $x }} @endforeach {{ sprintf('%.1f', '-0') }}
@php $max = '9223372036854775807'; $over = '9223372036854775808'; $more = '9223372036854775809'; @endphp
{{ $max == $over ? 1 : 0 }}{{ $over == $more ? 1 : 0 }}{{ $over == '9223372036854775808.0' ? 1 : 0 }} {{ $max <=> $over }} {{ $more <=> $over }} {{ '-9223372036854775809' <=> '-9223372036854775808' }} {{ '1e999' == '2e999' ? 1 : 0 }}
{{ collect([$max, $over])->unique()->count() }} {{ collect(['5', '5.0', '05', 'a'])->unique()->implode('|') }} {{ collect(['1,5', '１', "\t5", 'null', '5 ', 'abc', '1e400'])->unique()->count() }}
{{ collect([3, 1, 2])->sort(fn () => -1.5)->implode(',') }} {{ collect([3, 1, 2])->sort(fn () => 0.5)->implode(',') }}
B],
    'strtotime false for odd text' => ['main' => <<<'B'
@foreach(['1700000000', '12345678', '2024.01.02', 'IV', 'XII', 'iv', '-', '+', '-abc', '0', '1234567', '99999', '2024.13.02', '24.12.02 10:00', '1000000', '5 x', '2023/24', 'v 2', '10am-2'] as $text){{ ($ts = strtotime($text)) ? $ts : 'none' }} @endforeach
B],
    'limit with tags' => ['main' => <<<'B'
{!! Str::limit('a <b class=">">bold</b> text here', 3, '...', true) !!} {!! Str::limit('a <b>bold</b> text here', 8, '...', true) !!} {!! Str::limit('1 < 2 and 3 > 2 ok', 7, '...', true) !!} {!! Str::limit('abc def <', 5, '...', true) !!}
{{ Js::from('x', JSON_PRETTY_PRINT) }} {{ Js::from(1.5, JSON_PRETTY_PRINT) }} {{ Js::from([], JSON_PRETTY_PRINT) }} {{ Js::from(['a' => [1, []]], JSON_PRETTY_PRINT) }}
B],
    'collection push' => ['main' => <<<'B'
@php $items = collect(); foreach ([1,2,3] as $r) { $items->push($r * 2); } @endphp {{ $items->count() }}@foreach($items as $i) {{ $i }}@endforeach
@php $c = collect([1]); $c->push(2)->push(3, 4); $n = $c->push(5)->count(); @endphp {{ $n }} {{ $c->implode(',') }} {{ $c->push(6)->sum() }} {{ $c->count() }}
@php $g = ['a' => collect(), 'b' => ['c' => collect([1])]]; $g['a']->push('x'); $g['b']['c']->push(2); $k = 'a'; $g[$k]->push('y'); @endphp {{ $g['a']->implode(',') }} {{ $g['b']['c']->implode(',') }}
@php $g = [collect(), collect(), collect()]; $i = 0; $g[$i++]->push('x')->push('y'); $g[$i++]->push('z'); @endphp {{ $i }} {{ $g[0]->count() }}{{ $g[1]->count() }}{{ $g[2]->count() }}
@php $o = (object) ['list' => collect()]; $o->list->push(1); $f = 'list'; $o->$f->push(2); $v = 'o'; $$v->list->push(3); @endphp {{ $o->list->implode(',') }}
@php $c = collect(); $c->push($c->count())->push($c->count()); $c->push($c->push('in')->count()); @endphp {{ $c->implode(',') }}
@php $c = collect(['a' => 1, 7 => 2]); $c->push(3); $c->push(4); @endphp {{ json_encode($c) }}
@php $c = collect([1]); $c?->push(2); $z = null; $z?->push(1); $m = 'push'; $c->$m(3); @$c->push(4); @endphp {{ $c->implode(',') }}
@php $c = collect(); $c->push(); $c->push(null); $c->push([1, [2]]); @endphp {{ json_encode($c) }}
@php $s = collect([1, 2])->map(function ($x) { $o = collect(); $o->push($x); $o->push($x); return $o->count(); }); @endphp {{ $s->implode(',') }}
@php $a = collect([1, 2]); $b = $a->map(fn ($x) => $x); $a->push(3); $b->push(4); $d = collect($a->all()); $a->push(5); $d->push(6); @endphp {{ $a->implode(',') }} {{ $b->implode(',') }} {{ $d->implode(',') }}
@php $c = collect(); true && $c->push(1); false ? $c->push(2) : $c->push(3); $x = collect([1])->push(2)->push(3); @endphp {{ $c->implode(',') }} {{ $x->implode(',') }}
@php $c = collect([1,2]); foreach ($c as $x) { $c->push($x * 10); if ($c->count() > 9) break; } @endphp {{ $c->implode(',') }}
B],
    'collection push in a loop' => ['main' => <<<'B'
@php $c = collect(); @endphp @foreach([1,2] as $x)@php($c->push($x)) @endforeach {{ $c->implode(',') }}
B],
];
