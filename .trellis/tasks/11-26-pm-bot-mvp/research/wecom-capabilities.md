# 企业微信接入能力调研

调研时间：2026-11-26。结论用于确定 MVP 的接入方式；不确定项标注为「待验证」，并给出降级方案。

## 结论摘要

- 群内指令入口：企业微信「智能机器人」可被加入企业内部群，识别群内 @ 消息并回复，支持模板卡片与卡片按钮回调事件。可作为创建项目、提交交付物、验收等向导式交互的载体。
- 定时推送：智能机器人的即时回复依赖消息上下文；是否能向指定群主动推送需要在第一阶段做接口验证。若不可用，降级为「项目群机器人 Webhook」推送，Webhook 消息支持文本/Markdown，并可用 `mentioned_list` @ 指定成员。
- 成员定位：负责人需要映射到企微 `userid`。优先使用通讯录检索接口按姓名匹配；若应用无通讯录权限，降级为「机器人列出候选成员由操作人选择」或「成员点击卡片自行认领」。

## 证据

- 智能机器人可加入内部群、识别 @ 消息并回复：[How to Use Smart Robot](https://open.work.weixin.qq.com/help/wap/detail?docid=21663)
- 模板卡片事件与按钮回调：[事件格式 - 模板卡片事件推送](https://qiyeweixin.apifox.cn/doc-417806)
- 被动回复消息格式（卡片更新、按钮文案更新）：[被动回复消息格式](https://qiyeweixin.apifox.cn/doc-417899)
- 接收消息与事件中的 `FromUserName` 为企业内成员 `userid`：[接受消息与事件](https://qiyeweixin.apifox.cn/doc-417809)
- 主动推送能力（第三方 SDK 描述，非官方文档）：[wecom-aibot-sdk-python](https://pypi.org/project/wecom-aibot-sdk-python/)、[wecom-new-bot-svr](https://pypi.org/project/wecom-new-bot-svr/)

## 待验证项

1. 智能机器人能否按 `chatid` 主动推送消息到群，是否受频率或上下文限制。
2. 群内消息回调是否携带被 @ 成员的 `userid` 列表；若携带，负责人选择可直接复用。
3. 通讯录检索接口所需的最小权限与配置方式。
4. 卡片按钮回调的响应时限（是否必须 5 秒内 ACK）。

## 降级策略

- 主动推送不可用 → 项目群额外添加「群机器人」，通过 Webhook 发送定时进度与催办，`mentioned_list` 填节点负责人 `userid`。
- 无法解析被 @ 成员 → 创建向导中按姓名检索，重名时列出候选。
- 通讯录权限不可用 → 节点负责人改为「成员点击卡片认领」，或由项目负责人手动输入成员账号。
