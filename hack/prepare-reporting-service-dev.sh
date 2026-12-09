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
  echo "> Using existing TLS certificate in ${dev_dir} (delete the directory to regenerate it)"
  exit 0
fi

echo "> Generating self-signed TLS certificate for localhost in ${dev_dir}"
# generate_cert.go is shipped with Go and writes cert.pem and key.pem into the current directory.
(cd "${dev_dir}" && go run "$(go env GOROOT)/src/crypto/tls/generate_cert.go" \
  --host localhost,127.0.0.1 \
  --ecdsa-curve P256 \
  --ca)
