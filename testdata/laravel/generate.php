<?php
// Renders the templates of cases.php with real Laravel and writes the output to
// expected.json, which laravel_test.go compares this library against.
//
//	composer require laravel/framework   (in an empty directory)
//	php testdata/laravel/generate.php /path/to/that/directory/vendor

error_reporting(E_ALL & ~E_DEPRECATED); // a Laravel app logs these, it does not print them
require $argv[1].'/autoload.php';

use Illuminate\Config\Repository;
use Illuminate\Container\Container;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Filesystem\FilesystemServiceProvider;
use Illuminate\Foundation\Application;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\ViewErrorBag;
use Illuminate\Support\MessageBag;
use Illuminate\Translation\TranslationServiceProvider;
use Illuminate\View\ViewServiceProvider;

// The class aliases a Laravel app has, such as Js and Str.
foreach (Facade::defaultAliases() as $alias => $class) {
    class_alias($class, $alias);
}

$root = sys_get_temp_dir().'/phpblade-oracle-'.getmypid();
$files = new Filesystem;
$expected = [];

foreach (require __DIR__.'/cases.php' as $name => $views) {
    $files->deleteDirectory($root);
    foreach ($views as $view => $source) {
        $path = $root.'/views/'.str_replace('.', '/', $view).'.blade.php';
        $files->ensureDirectoryExists(dirname($path));
        $files->put($path, $source);
    }
    $files->ensureDirectoryExists($root.'/compiled');
    $files->ensureDirectoryExists($root.'/lang');
    $files->put($root.'/composer.json', '{"autoload":{"psr-4":{"App\\\\":"app/"}}}');

    $app = new Application($root);
    $app->instance('config', new Repository([
        'view' => ['paths' => [$root.'/views'], 'compiled' => $root.'/compiled', 'cache' => false],
        'app' => ['locale' => 'en', 'fallback_locale' => 'en'],
    ]));
    $app['env'] = 'production';
    $app->useLangPath($root.'/lang');
    Facade::clearResolvedInstances();
    Facade::setFacadeApplication($app);
    foreach ([FilesystemServiceProvider::class, TranslationServiceProvider::class, ViewServiceProvider::class] as $provider) {
        $app->register($provider);
    }
    $app->boot();
    Illuminate\View\Component::flushCache();
    Illuminate\View\Component::forgetFactory();
    $errors = (new ViewErrorBag)->put('default', new MessageBag(['title' => ['The title is required.']]));
    $app['view']->share('errors', $errors);
    $app['view']->share('plain', str('"><i>&amp;\''));
    $app['view']->share('markup', new Illuminate\Support\HtmlString('<b title="x">&amp;</b>'));
    try {
        $expected[$name] = ['views' => $views, 'want' => $app['view']->make('main')->render()];
    } catch (Throwable $e) {
        fwrite(STDERR, "$name: ".$e->getMessage()."\n");
        exit(1);
    }
}
$files->deleteDirectory($root);
file_put_contents(__DIR__.'/expected.json', json_encode($expected, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n");
echo count($expected)." cases\n";
