---
name: Pull request
about: Propose changes to the codebase
title: ''
labels: ''
assignees: ''
---

## Summary

<!-- What does this PR do, and why? -->

## Related issue

<!-- Link to the issue(s) this PR resolves, e.g. Fixes #123 -->

## Changes

<!-- Bullet-point the key changes. -->

- 

## Verification

- [ ] `make test` passes.
- [ ] Frontend builds (`npm --prefix web run build`).
- [ ] `make build` produces a working binary.
- [ ] API shape changes keep Go (`internal/api`) and TypeScript (`web/src/types`) aligned.
- [ ] Performance budgets (RAM / startup / binary size) not regressed.
- [ ] CHANGELOG updated if user-visible.

## Screenshots (optional)

<!-- Add screenshots for UI changes. -->