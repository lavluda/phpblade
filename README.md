# phpblade

Renders a subset of [Laravel Blade](https://laravel.com/docs/blade) templates in Go and
evaluates the PHP expressions in them. It is for Go programs that must render the
templates of an existing PHP application without changing them.

```go
views := blade.MapViews{"hello": `Hello {{ $name }}`}
renderer := blade.NewRenderer(views, blade.Env{Now: blade.DateFromTime(time.Now())})
html, err := renderer.Render("hello", blade.Scope{"name": blade.StrVal("Ada")})
```

Import it as `blade "github.com/lavluda/phpblade"`.

## Supported

- `{{ }}` (escaped like PHP `e()`), `{!! !!}`, `{{-- --}}`, `@{{ }}`, `@@`
- `@extends`, `@section` / `@endsection` / `@show`, `@yield`, `@include`
- `@if` / `@elseif` / `@else` / `@endif`, `@foreach` / `@endforeach`
- PHP expressions: variables, array access and literals, string concatenation, `??`,
  ternary and `?:`, `&&`, `||`, `!`, equality, casts, `isset`, `empty`
- `_i()` (format arguments as an array or one by one) and `__()` through a
  `Translator` you provide, `date()`, `preg_replace()`,
  and a few `Carbon` calls (`now`, `parse`, `format`, `diffInDays`)

## Not supported

Anything else, including `@php`, `@for`, `@forelse`, components and custom directives.
Compiling or rendering such a template returns an error instead of wrong output.

## License

MIT
