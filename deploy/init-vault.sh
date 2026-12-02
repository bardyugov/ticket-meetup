#!/bin/sh
set -eu
if ! vault read transit/keys/ticket-signing >/dev/null 2>&1; then
  vault secrets enable transit
  vault write transit/keys/ticket-signing type=ed25519 exportable=false
fi
vault policy write ticket-signer /setup/ticket-signer.hcl
umask 077
vault token create -policy=ticket-signer -no-default-policy -field=token > /vault-auth/.tickets
chown 65532:65532 /vault-auth/.tickets
mv /vault-auth/.tickets /vault-auth/tickets
