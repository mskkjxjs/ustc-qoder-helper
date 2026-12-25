## 修复像素主题下的签到和钱包显示

- 兼容官网把签到按钮放在钱包上方的布局。未签到时，余额旁和每日任务中的两个入口会合并为同一次签到，解决「发现重复的任务编号」导致的同步失败。
- 任一入口显示已签到就会跳过签到。两个入口的提交信息不一致时暂停签到，其他任务仍可同步。
- 恢复可用额度、待发放积分、下一笔发放金额和到期时间的显示。

## 升级

**Docker / OpenWrt** 用户请保留原数据目录、密钥和 Compose 配置，拉取 `ghcr.io/mskkjxjs/ustc-qoder-helper:0.6.2` 或 `latest` 并重新部署。也可通过 `docker load` 导入对应架构的离线包。

**Windows x64** 用户可在托盘右键退出助手，再用[新版 EXE](https://github.com/mskkjxjs/ustc-qoder-helper/releases/download/v0.6.2/ustc-qoder-helper-windows-amd64.exe) 替换旧文件。双击运行，单击托盘图标打开看板。账号与设置仍保存在 `%LOCALAPPDATA%\USTC-Qoder-Helper\data`。

此前多次同步失败的账号可能仍在等待重试。升级后点击「立即同步」即可按已有设置检查和领取。

Windows 版未进行代码签名，EXE 的 SHA-256 为 `f22989d3b5ab18e9412e7abebef7560cb30bdde2713e6be8d8bdcb63c9ed6870`。[第三方许可声明](https://github.com/mskkjxjs/ustc-qoder-helper/blob/v0.6.2/docs/windows-notices.txt)
