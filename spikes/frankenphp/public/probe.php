<?php
header('Content-Type: application/json');
echo json_encode(['served_by' => php_sapi_name(), 'php' => PHP_VERSION]);
