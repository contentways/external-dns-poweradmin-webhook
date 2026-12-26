#!/usr/bin/env bash
set -euo pipefail
# keep the packaged pdns service from starting on port 53
printf '#!/bin/sh\nexit 101\n' | sudo tee /usr/sbin/policy-rc.d > /dev/null
sudo chmod +x /usr/sbin/policy-rc.d
sudo apt-get update -q
sudo apt-get install -y -q pdns-server pdns-backend-sqlite3 \
  php-cli php-sqlite3 php-intl php-mbstring php-xml bind9-dnsutils
