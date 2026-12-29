# 文档目录

当前项目文档统一维护在 `docs/` 目录：

- [CLI 使用指南](./cli-usage.md)：全部子命令、参数与常用示例。
- [配置文件说明](./config-files.md)：`config.toml` 字段与传统配置兼容规则。
- [Linux systemd 安装](./linux-systemd-install.md)：部署、更新与卸载指南。
- [架构说明](./architecture.md)：模块划分、核心数据流、缓存/限流机制与已知边界。
- [rss2cloud Agent Skill](../skills/rss2cloud/SKILL.md)：面向 AI Agent 的调用契约与高频工作流。

## 维护约定

- 根目录 `README.md` 保持精简，提供简介、安装与快速开始。
- 文档直接反映当前实现状态，避免在正文顶部叠加补丁式注记。
