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
];
