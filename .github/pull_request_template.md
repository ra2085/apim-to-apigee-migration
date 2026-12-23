## Summary

- What changed and why:

## Verification

- [ ] `go test -race ./...` passes
- [ ] `./scripts/check-public-hygiene.sh` passes

## Public Hygiene Checklist

- [ ] No customer names, domains, real APIM exports, tokens, keys, or tenant/subscription IDs
- [ ] No unreleased product roadmap dates or unverified SLA commitments
- [ ] No raw copies of local/personal agent skills (reference pinned upstream `apigee-samples` skills instead)
