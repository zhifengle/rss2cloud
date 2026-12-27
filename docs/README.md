# 文档目录

当前项目文档统一维护在 `docs/` 目录，按用途分为使用配置、架构规范、设计提案与归档记录。

## 使用与配置

- [CLI 使用指南](./cli-usage.md)
- [配置文件说明](./config-files.md)
- [Linux systemd 安装](./linux-systemd-install.md)

## 架构与规范

- [架构说明](./architecture.md)
- [cloudfs 接口契约](./cloudfs-contract.md)
- [路径与命令语义规范](./fs-path-and-cli-spec.md)
- [115 Provider 约束](./provider-115-spec.md)
- [fs/cloudfs 与 CLI 当前实现状态](./fs-current-status.md)

## 路线图与设计提案

- [面向 Agent / Skill 的 CLI 完善设计方案](./agent-cli-and-skill-design.md)
- [rss2cloud Agent Skill](../skills/rss2cloud/SKILL.md)
- [115 上传功能实现方案（Phase 1+2 已实现，Phase 3 提案）](./proposals/upload-implementation.md)

## 归档记录

- [`fs shell` Readline 迁移说明](./archive/fs-shell-readline-migration.md)

## 阅读建议

- 初次部署或上手命令：先看 [CLI 使用指南](./cli-usage.md)、[配置文件说明](./config-files.md) 与 [Linux systemd 安装](./linux-systemd-install.md)。
- 理解整体设计与边界：从 [架构说明](./architecture.md) 入手，再读 [cloudfs 接口契约](./cloudfs-contract.md)、[路径与命令语义规范](./fs-path-and-cli-spec.md) 和 [115 Provider 约束](./provider-115-spec.md)。
- 查看当前落地范围：阅读 [fs/cloudfs 与 CLI 当前实现状态](./fs-current-status.md)。
- 关注后续演进：阅读 [面向 Agent / Skill 的 CLI 完善设计方案](./agent-cli-and-skill-design.md) 与 [115 上传功能实现方案（Phase 1+2 已实现，Phase 3 提案）](./proposals/upload-implementation.md)。
- 追溯历史迁移背景：参见归档的 [`fs shell` Readline 迁移说明](./archive/fs-shell-readline-migration.md)。

## 维护约定

- 根目录 `README.md` 面向用户提供项目简介与快速开始，不作为新增技术文档的持续维护入口。
- `docs/` 承载架构、规范、设计提案与归档记录；新增文档按用途归入对应目录并在本页登记。
