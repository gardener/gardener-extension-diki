#!/usr/bin/env bash

# SPDX-FileCopyrightText: Contributors to the Gardener project
#
# SPDX-License-Identifier: Apache-2.0

set -o errexit
set -o nounset
set -o pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
dev_dir="${repo_root}/dev/diki-reporting-service"

mkdir -p "${dev_dir}"

if [[ -f "${dev_dir}/cert.pem" && -f "${dev_dir}/key.pem" ]]; then
  echo "> Using existing TLS certificate in ${dev_dir}"
else
  echo "> Generating self-signed TLS certificate for localhost in ${dev_dir}"
  # generate_cert.go is shipped with Go and writes cert.pem and key.pem into the current directory.
  (cd "${dev_dir}" && go run "$(go env GOROOT)/src/crypto/tls/generate_cert.go" \
    --host localhost,127.0.0.1 \
    --ecdsa-curve P256 \
    --ca)
fi

credentials_file="${dev_dir}/s3-credentials"
if [[ -f "${credentials_file}" ]]; then
  echo "> Using existing object store credentials ${credentials_file}"
else
  echo "> Writing placeholder object store credentials to ${credentials_file}, replace them with real ones"
  (umask 077 && cat > "${credentials_file}" <<EOF
# Placeholder credentials. Replace them with either static credentials or web identity credentials:
# role_arn = arn:aws:iam::<account-id>:role/<role-name>
# web_identity_token_file = /absolute/path/to/token
[default]
aws_access_key_id = placeholder-access-key-id
aws_secret_access_key = placeholder-secret-access-key
EOF
  )
fi
