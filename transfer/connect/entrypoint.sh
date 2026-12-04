#!/bin/bash
set -euo pipefail

config=/run/addp-connect
export CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_PASSWORD="$(<"$config/store-password")"
export CONNECT_LISTENERS_HTTPS_SSL_KEY_PASSWORD="$CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_PASSWORD"
export CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_PASSWORD="$CONNECT_LISTENERS_HTTPS_SSL_KEYSTORE_PASSWORD"
trust=$(mktemp -d /tmp/addp-connect-trust.XXXXXXXX)
export CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_LOCATION="$trust/ca.p12"
keytool -importcert -noprompt -alias addp-connect -file "$config/ca.pem" -storetype PKCS12 \
    -keystore "$CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_LOCATION" \
    -storepass:env CONNECT_LISTENERS_HTTPS_SSL_TRUSTSTORE_PASSWORD >/dev/null
exec /docker-entrypoint.sh "$@"
