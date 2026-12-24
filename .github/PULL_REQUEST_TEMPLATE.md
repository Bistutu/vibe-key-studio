## Summary / 变更摘要

<!-- Describe what this PR changes and why. -->

## Type of Change / 变更类型

- [ ] Bug fix / 缺陷修复
- [ ] New feature / 新功能
- [ ] New AI App Profile / 新增 AI 应用预设
- [ ] AU05 HID protocol or macOS automation / 硬件协议或 macOS 自动化
- [ ] UI / Theme polish / 界面与主题优化
- [ ] Documentation / CI / Packaging / 文档与构建发布

## Verification / 验证清单

- [ ] `CGO_ENABLED=0 go vet ./...` passes with 0 warnings
- [ ] `CGO_ENABLED=0 go test -count=1 ./...` passes across all packages
- [ ] `npm --prefix frontend run build` (`vue-tsc` + `vite build`) passes
- [ ] `CGO_ENABLED=0 go tool mygo generate` leaves no uncommitted diff in `frontend/src/mygo.ts`
- [ ] Verified both `GOOS=darwin GOARCH=arm64` and `GOOS=darwin GOARCH=amd64` compile (`CGO_ENABLED=0`)
- [ ] Checked Light & Dark themes (if UI changed) and confirmed no personal paths/secrets are included

## Screenshots / Notes (Optional)

<!-- Attach before/after screenshots or hardware probe logs if applicable. -->
