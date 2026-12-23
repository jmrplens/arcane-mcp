## Summary

<!-- What does this change do, and why? -->

Closes #

## Type of change

- [ ] Bug fix
- [ ] New or changed catalog action
- [ ] New Arcane release (spec update)
- [ ] Refactoring (no behaviour change)
- [ ] Documentation
- [ ] CI, build or tooling

## Checklist

- [ ] `make check` passes (generated code and tool reference current, 1:1 audit, vet, unit tests)
- [ ] `make lint` reports 0 issues
- [ ] Coverage stays at or above 90% (`make cover`)
- [ ] Actions changed in `api/*.yaml` and regenerated with `make generate`; no `zz_generated_*` file edited by hand
- [ ] Every action that deletes or replaces state is destructive (needs `confirm: true`)
- [ ] Unit tests (`httptest`) added; e2e scenario on all three surfaces, or a reason in `test/e2e/untested.yaml`
- [ ] User-facing change documented in the site in English and Spanish; `make gen-tool-reference` and `make inventory` rerun when the catalog changed
- [ ] Every new source file opens with the copyright and license header: `make check-file-headers` (`make fix-file-headers` writes it)
- [ ] Conventional Commits, no AI attribution, no secrets
- [ ] Every commit is signed off by its author (`git commit -s`), which certifies the [Developer Certificate of Origin](https://github.com/jmrplens/arcane-mcp/blob/main/CONTRIBUTING.md#developer-certificate-of-origin); `make check-dco` says which are not

## How to test

<!-- Commands, tool calls or e2e tests a reviewer can run. -->
