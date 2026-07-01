<?php
$host = getenv('AMQP_HOST') ?: 'localhost';
$port = (int) (getenv('AMQP_PORT') ?: 5672);
$user = getenv('AMQP_USER') ?: 'spryker';
$pass = getenv('AMQP_PASS') ?: 'secret';

$conn = new AMQPConnection(['host' => $host, 'port' => $port,
    'login' => $user, 'password' => $pass]);
$conn->connect();
$channel = new AMQPChannel($conn);

$exchange = new AMQPExchange($channel);
$exchange->setName('lab.spike');
$exchange->setType(AMQP_EX_TYPE_DIRECT);
$exchange->setFlags(AMQP_DURABLE);
$exchange->declareExchange();

$queue = new AMQPQueue($channel);
$queue->setName('lab.spike.q');
$queue->setFlags(AMQP_DURABLE);
$queue->declareQueue();
$queue->bind('lab.spike', 'k');

$payload = 'hello-' . getmypid();
$exchange->publish($payload, 'k');

$msg = null;
for ($i = 0; $i < 30 && $msg === null; $i++) {
    $msg = $queue->get(AMQP_AUTOACK);
    if ($msg === false) { $msg = null; usleep(200000); }
}

if ($msg === null || $msg->getBody() !== $payload) {
    fwrite(STDERR, "ROUNDTRIP_FAIL\n");
    exit(1);
}
echo "ROUNDTRIP_OK {$msg->getBody()}\n";
