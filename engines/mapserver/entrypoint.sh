#!/bin/sh
set -eu
if [ ! -s /run/secrets/mapserver-token ] || [ ! -s /run/secrets/mapserver-pgpass ]; then
    echo 'Managed MapServer requires nonempty token and PostgreSQL password files.' >&2
    exit 1
fi
install -d -m 0750 -o root -g www-data /run/addp-mapserver
install -m 0400 -o www-data /run/secrets/mapserver-token /run/addp-mapserver/token
install -m 0600 -o www-data /run/secrets/mapserver-pgpass /run/addp-mapserver/pgpass
set +u
. /etc/apache2/envvars
set -u
install -d "$APACHE_RUN_DIR"
install -d -o "$APACHE_RUN_USER" -g "$APACHE_RUN_GROUP" "$APACHE_RUN_DIR/socks" "$APACHE_LOCK_DIR"
exec /usr/sbin/apache2 -D FOREGROUND
