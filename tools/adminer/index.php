<?php
/**
 * On the very first visit (no driver GET param, no session, no POST),
 * auto-submit a hidden login form using DB credentials from env vars.
 * All subsequent requests fall through to adminer.php normally.
 */
$server   = getenv('DB_HOST')     ?: 'postgres';
$user     = getenv('DB_USER')     ?: '';
$password = getenv('DB_PASSWORD') ?: '';
$database = getenv('DB_NAME')     ?: '';

$driverInUrl = (bool) array_intersect(array_keys($_GET), ['pgsql', 'mysql', 'sqlite', 'oracle', 'mssql']);

// Adminer serves its static assets (functions.js, jush.js, default.css, …) via ?file= / ?script=
// requests that carry no driver param. Let those fall through to adminer.php instead of being
// intercepted by the auto-login below — otherwise the browser receives the login HTML in place
// of the JS/CSS and the UI breaks ("Unexpected token '<'").
$isAsset = isset($_GET['file']) || isset($_GET['script']);

if (!$isAsset && !$driverInUrl && !isset($_GET['username']) && !isset($_POST['auth']) && $server && $user && $password) {
    ?><!DOCTYPE html>
    <html><body>
    <form id="f" method="post"
          action="?pgsql=<?= urlencode($server) ?>&username=<?= urlencode($user) ?>&db=<?= urlencode($database) ?>">
        <input type="hidden" name="auth[driver]"   value="pgsql">
        <input type="hidden" name="auth[server]"   value="<?= htmlspecialchars($server) ?>">
        <input type="hidden" name="auth[username]" value="<?= htmlspecialchars($user) ?>">
        <input type="hidden" name="auth[password]" value="<?= htmlspecialchars($password) ?>">
        <input type="hidden" name="auth[db]"       value="<?= htmlspecialchars($database) ?>">
    </form>
    <script>document.getElementById('f').submit();</script>
    </body></html>
    <?php
    exit;
}

if (basename($_SERVER['DOCUMENT_URI'] ?? $_SERVER['REQUEST_URI']) === 'adminer.css' && is_readable('adminer.css')) {
    header('Content-Type: text/css');
    readfile('adminer.css');
    exit;
}

function adminer_object() {
    $plugins = [];
    foreach (glob('plugins-enabled/*.php') as $plugin) {
        $plugins[] = require($plugin);
    }
    return new \Adminer\Plugins($plugins);
}

require('adminer.php');
