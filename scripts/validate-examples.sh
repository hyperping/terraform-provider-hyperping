#!/usr/bin/env bash
# Run terraform validate against the provider built from this checkout.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/bin"
go build -o "$work/bin/terraform-provider-hyperping" .
export TF_CLI_CONFIG_FILE="$work/dev.tfrc"
export TF_IN_AUTOMATION=true CHECKPOINT_DISABLE=1
cat > "$TF_CLI_CONFIG_FILE" <<EOF
provider_installation {
  dev_overrides {
    "hyperping/hyperping" = "$work/bin"
  }
  direct {}
}
EOF
cat > "$work/provider.tf" <<'EOF'
terraform {
  required_providers {
    hyperping = { source = "hyperping/hyperping" }
  }
}
EOF
mkdir "$work/quick"
awk '/^## Quick Start$/ { in_start=1; next } in_start && /^```hcl/ { code=1; next } code && /^```/ { exit } code { print }' README.md > "$work/quick/main.tf"
test -s "$work/quick/main.tf"
terraform -chdir="$work/quick" validate -no-color
result=0
for example in examples/{resources,data-sources}/hyperping_*/*.tf; do
  dir="$work/$example.d"
  mkdir -p "$dir"
  cp "$work/provider.tf" "$example" "$dir/"
  echo "$example"
  terraform -chdir="$dir" validate -no-color || result=1
done
TF_VALIDATE_PROVIDER=1 go test -count=1 ./cmd/import-generator -run '^TestGeneratedConfigurationValidates$'
exit "$result"
