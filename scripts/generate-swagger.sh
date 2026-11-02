#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
# Dispatch cases in validation/http.go carry their own operation annotations.
swag init -g internal/api/handler.go --parseInternal --parseFuncBody -o docs
