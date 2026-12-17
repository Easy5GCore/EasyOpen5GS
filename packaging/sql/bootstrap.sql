-- Creates the EasyOpen5GS management database and its account. The account
-- authenticates with unix_socket: only the OS user "easyopen5gs" can use it.
CREATE DATABASE IF NOT EXISTS easyopen5gs CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER IF NOT EXISTS 'easyopen5gs'@'localhost' IDENTIFIED VIA unix_socket;
GRANT ALL PRIVILEGES ON easyopen5gs.* TO 'easyopen5gs'@'localhost';
FLUSH PRIVILEGES;
