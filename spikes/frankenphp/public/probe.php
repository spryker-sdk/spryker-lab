<?php
$required = [
    'pdo_pgsql', 'pdo_mysql', 'intl', 'gd', 'bcmath',
    'redis', 'amqp', 'Zend OPcache', 'sockets', 'pcntl', 'zip',
];
$loaded = array_map('strtolower', get_loaded_extensions());
$missing = [];
foreach ($required as $ext) {
    if (!in_array(strtolower($ext), $loaded, true)) {
        $missing[] = $ext;
    }
}
header('Content-Type: application/json');
echo json_encode(['extensions_ok' => $missing === [], 'missing' => $missing]);
