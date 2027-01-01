## 适配 Qoder 任务奖励直接到账

v0.6.3 修复了官网更改领取规则后，助手提示「未读取到个人额度」、任务已达标却无法领取的问题。

- 看板显示当前可用额度、席位用量、总使用率和官网领取条件。余额超出每日任务上限时，可以看到还需使用多少积分。
- 每日签到和校园卡奖励按官网当前的余额上限检查。例如上限为 1,000 时，余额恰好 1,000 也符合余额条件。其他领取条件和剩余名额以官网任务卡为准。
- 每领一笔都会重新同步。若签到到账后余额超过上限，助手会等余额重新达标再领取下一笔每日奖励。每月任务和悬赏仍按各自的任务状态判断。
- 保留旧版待发放队列和使用率阈值的兼容逻辑，沿用原账号、领取设置和防重复提交记录。

## 升级

**Docker / OpenWrt** 用户请保留原数据目录和密钥，拉取 `ghcr.io/mskkjxjs/ustc-qoder-helper:0.6.3` 或 `latest` 并重新部署。也可通过 `docker load` 导入对应架构的离线包。

**Windows x64** 用户可在托盘菜单中选择「检查更新」，或退出助手后用[新版 EXE](https://github.com/mskkjxjs/ustc-qoder-helper/releases/download/v0.6.3/ustc-qoder-helper-windows-amd64.exe) 替换旧文件。

升级后等待下一次定时检查，或点击「立即同步」按已有设置检查和领取。

Windows 版未进行代码签名。可在附件 `SHA256SUMS` 中核对 EXE 和容器离线包的校验值。[第三方许可声明](https://github.com/mskkjxjs/ustc-qoder-helper/blob/v0.6.3/docs/windows-notices.txt)
