## 官网主题轮换兼容

**本次重新发布的 v0.6.2 已替换同名旧版。** 已安装旧版的用户需要重新拉取镜像并重建容器，或重新下载 EXE。Windows 文件版本为 `0.6.2.1`。

- 签到、任务和续领开关通过表单、任务编号和状态识别。钱包通过可见标签读取余额、待发放积分和下一笔到期时间。官网仍可每天轮换主题。
- 移动或重复显示的签到入口只处理一次。任一入口显示已签到就会跳过签到。
- 签到信息冲突或普通任务编号重复时，仅暂停对应任务，其他可识别任务继续同步和领取。
- 账号配置、密钥和防重复领取记录沿用原有数据。官网若更改接口或状态含义，仍可能需要适配。

## 升级

**Docker / OpenWrt** 用户请保留原数据目录、密钥和 Compose 配置，拉取 `ghcr.io/mskkjxjs/ustc-qoder-helper:0.6.2` 或 `latest` 并重新部署。也可通过 `docker load` 导入对应架构的离线包。

**Windows x64** 用户可在托盘右键退出助手，再用[新版 EXE](https://github.com/mskkjxjs/ustc-qoder-helper/releases/download/v0.6.2/ustc-qoder-helper-windows-amd64.exe) 替换旧文件。双击运行，单击托盘图标打开看板。账号与设置仍保存在 `%LOCALAPPDATA%\USTC-Qoder-Helper\data`。

此前多次同步失败的账号可能仍在等待重试。升级后点击「立即同步」即可按已有设置检查和领取。

Windows 版未进行代码签名，EXE 的 SHA-256 为 `3ec7923bbd84286b360477ec60ed7127a050850bdd3a4ecbc90a4dc52bf2daed`。[第三方许可声明](https://github.com/mskkjxjs/ustc-qoder-helper/blob/v0.6.2/docs/windows-notices.txt)
