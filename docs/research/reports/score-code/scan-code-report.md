# 内网通客户端“扫码积分”（试试手气）逆向分析报告

本文记录对 Windows 客户端“试试手气”扫码积分流程的静态逆向分析。分析目标与积分码报告相同：`nwt.exe` 解包后的 `ShiYeLine.exe`（PE32 x86，ImageBase `0x400000`）。文中示例均使用人工合成数据，未在真实 Windows 客户端中执行，也未访问二维码中的外部服务器。

## 1. 结论

- **入口**：积分窗口 `ScoreDialog.xml` 中按钮 403（“试试手气”）打开 `ScanCodeDialog.xml`。对话框展示二维码图片（控件 102）与 4 位验证码输入框（控件 104，`Limit="4"`）。
- **二维码内容**：`http://www.51nwt.com/api/sc.php?t=<token>`。其中 `<token>` 是紧凑 JSON 的 UTF-8 字节做标准 Base64 后的字符串，不含签名或加密。
- **JSON 字段**：`{"a":"<CorpId>","b":"<联系人总数>","c":"<联系人状态计数>","d":"<4位随机验证码>","v":"3.4"}`。
- **验证码**：客户端用 `rand() % 26 + 'a'` 连续生成 4 个小写字母，保存在全局 `0xb31fa0`；校验输入时用 `_wcsicmp` 做不区分大小写的比较。
- **积分生成**：验证码匹配后，客户端在本地计算积分，不依赖扫码网页或服务器回调。每次奖励 `rand() % 50`，结果为 0 时改为 1（即 1–49 分）；每 5 分钟“在线时间窗口”的奖励池初始为 100，扣完后再验证成功只能得到 0 分并显示“扫码过于频繁！请过几分钟再试”。
- **一次性**：验证成功后清空当前二维码 URL、图片路径、4 位验证码和缓存标识，因此旧验证码失效，下次需要重新生成二维码和验证码。

## 2. 关键地址

| 地址 | 用途 |
|---|---|
| `0x466da0` | `ScoreDialog` 消息映射，按钮 `0x193`（403，试试手气）绑定 `FUN_00468210` |
| `0x464800` | `CScanCodeDialog` 构造，加载 `ScanCodeDialog.xml` |
| `0x4648a0` | `CScanCodeDialog::OnInitDialog`，调用 `0x5edcb0` 生成并加载二维码图片 |
| `0x5edcb0` | 生成 4 位验证码、JSON、Base64 token、二维码 URL、BMP 路径，并调用 QR 编码 |
| `0x593ce0` | 无符号整数转十进制宽字符串（`%u`） |
| `0x6430c0` | 将参数表 `{a,b,c,d,v}` 序列化为紧凑 JSON |
| `0x5936f0` | 将 JSON 宽字符串转 UTF-8 后做 Base64 |
| `0x593620` / `0x59a9e0` | Base64 编码实现（标准字母表 `A-Za-z0-9+/`，`=` 补齐） |
| `0x5b7f30` | 写入固定 URL 前缀 `http://www.51nwt.com/api/sc.php` |
| `0x5b7a20` | 生成图片目录 `<CAppCfg 基路径>\cache\temp` |
| `0x592690` | `CoCreateGuid` 后把 16 字节 GUID 格式化为 32 位小写十六进制，用作 BMP 文件名 |
| `0x642d40` | 调用二维码编码函数 `0x703870`，将矩阵写成 24 位 BMP 文件 |
| `0x425200` | 验证码输入处理（长度必须为 4），调用 `0x5ee380` |
| `0x5ee380` | 验证验证码、计算随机奖励、更新积分与窗口状态、清空缓存 |
| `0x5ed810` | 结算在线时长；`0x5ee380` 在发奖前以参数 `1` 调用 |
| `0x5eee80` | 保存积分记录（临时减去随机偏移后写入 SQLite `Score` 表） |
| `0x594630` | 检查二维码 BMP 文件是否存在 |
| `0x422e00` | 比较 CorpId 与缓存值 |

## 3. 二维码与验证码生成流程

点击“试试手气”后，`FUN_00468210` 构造 `CScanCodeDialog` 并 `DoModal`。`OnInitDialog`（`0x4648a0`）读取：

- `FUN_004f4150()` 返回的联系人/用户数据管理器对象，取 `+0x6c` 作为 `b`（该偏移是 `+0x50` 处容器的大小/记录数）。
- `FUN_0044ace0()` 遍历同一容器，统计条目字段 `+0x210 != 4` 的数量作为 `c`。
- 全局 `DAT_00b28e58`（配置项 `CorpId`，32 位小写十六进制；缺失时用 `CoCreateGuid` 生成并写入配置）作为 `a`。

然后调用 `FUN_005edcb0`：

1. 若缓存不可用（图片路径为空、文件不存在、CorpId/`b`/`c` 与缓存不同），则清空 `0xb31fa0`，用 `rand() % 26 + 0x61` 追加 4 个小写字母作为验证码 `d`。
2. 构造有序参数表并序列化为紧凑 JSON：
   ```json
   {"a":"<CorpId>","b":"<b>","c":"<c>","d":"<4位验证码>","v":"3.4"}
   ```
   键顺序为 `a, b, c, d, v`；值为字符串类型；`v` 固定为字面量 `3.4`。
3. 将 JSON 转 UTF-8，再经标准 Base64 得到 `token`；拼接成：
   ```text
   http://www.51nwt.com/api/sc.php?t=<token>
   ```
   存入全局 `0xb31f68`。客户端本身不发起该 HTTP 请求，URL 仅编码进二维码，由扫码端访问。
4. 生成图片路径：
   ```text
   <CAppCfg+0x20 基路径>\cache\temp\<32位GUID十六进制>
   ```
   存入全局 `0xb31f84`；调用 `0x642d40` 把二维码载荷编码成 24 位 BMP 并写入该文件。
5. 将图片路径返回给对话框，加载到图片控件 102，并把焦点放到输入框 104。

缓存复用条件：图片文件存在、CorpId 与缓存 `0xb31fbc` 相同、`b`/`c` 与缓存 `0xb31fd8`/`0xb31fdc` 相同；否则重新生成验证码和二维码。关闭对话框但未验证成功时会保留缓存，重新打开仍是同一验证码。

## 4. 验证与积分生成

输入回调 `0x425200` 从编辑框取出字符串，长度必须等于 4，然后调用 `0x5ee380`（`in_EAX` 指向输入字符串，`EBX` 指向对话框 `+0x3ec` 的奖励输出字段）：

1. 用 `_wcsicmp` 比较输入与全局 `0xb31fa0`，不匹配返回 0，界面显示“无效的验证码。”。
2. 调用 `FUN_005ed810(1)` 结算在线时长（该函数同时按“在线满 1 小时”规则可能给主积分加 1，阈值 `3600000` 毫秒）。
3. 计算当前时间基线：
   ```text
   now = uint64(record+0x10) + uint64(record+0x18)
   ```
   即记录中的已结算在线毫秒数与未满 1 小时的余数在线毫秒数之和，使用在线时长而不是系统时钟。
4. 窗口与奖励池：
   ```text
   if (last_window_baseline == 0 || now - last_window_baseline >= 300000)
       pool = 100
       last_window_baseline = now
   reward = 0
   if (pool > 0):
       reward = rand() % 50
       if reward == 0: reward = 1
       if reward > pool: reward = pool
       pool -= reward
   ```
   - 单次验证成功奖励范围为 **1–49 分**（池不足时截断为池剩余值）。
   - 同一个 5 分钟（`0x493e0 = 300000` 毫秒在线时间）窗口内累计最多 **100 分**。
   - 池为 0 时仍算验证成功并返回 1，但奖励为 0。
5. 把 `reward` 写入 `record+0x08` 的 64 位积分余额（内存中实际保存的是“真实积分 + 启动时随机偏移 `0xb31fe0`”，界面显示和落盘前再减去该偏移）。
6. 记录 `record+0x30/+0x34` 当前时间基线，调用 `FUN_005eee80` 保存到 SQLite `Score` 表（列包含 `Score`、`OnlineTime`、`OddTime`、`LastSignIn`、`LastBet`、`LastScanScore`）。
7. 清空全局 `0xb31f68`（URL）、`0xb31f84`（图片路径）、`0xb31fa0`（验证码）、`0xb31fbc`（缓存 CorpId），返回 1。

`record` 是启动时从 `DAT_00b32018` 起 500 条 `0x38` 字节记录中随机选中的一条（索引 `GetTickCount() % 500`，指针存放在 `DAT_00b31f1c`）。

## 5. 结果界面

`0x425200` 返回成功后向对话框发送 `WM_COMMAND` ID 1，`DoModal` 返回 1。`FUN_00468210` 读取对话框 `+0x3ec` 的奖励值并打开 `AddScoreDialog.xml` 对话框：

- 奖励 `!= 0`：使用 `GoodLuck.png` 与 `IDS_GOOD_LUCK_FORMAT`（“恭喜你！获得 %d 个积分”）显示本次奖励。
- 奖励 `== 0`：保留布局默认的 `BadLuck.png` 与 `IDS_BAD_LUCK`（“扫码过于频繁！请过几分钟再试”）。这发生在 5 分钟窗口的 100 分池被扣完时。

## 6. 合成示例

取合成值 `CorpId=00112233445566778899aabbccddeeff`、`b=12`、`c=5`、验证码 `d=abcd`、`v=3.4`：

```text
JSON = {"a":"00112233445566778899aabbccddeeff","b":"12","c":"5","d":"abcd","v":"3.4"}
token = eyJhIjoiMDAxMTIyMzM0NDU1NjY3Nzg4OTlhYWJiY2NkZGVlZmYiLCJiIjoiMTIiLCJjIjoiNSIsImQiOiJhYmNkIiwidiI6IjMuNCJ9
QR URL = http://www.51nwt.com/api/sc.php?t=eyJhIjoiMDAxMTIyMzM0NDU1NjY3Nzg4OTlhYWJiY2NkZGVlZmYiLCJiIjoiMTIiLCJjIjoiNSIsImQiOiJhYmNkIiwidiI6IjMuNCJ9
```

## 7. 边界与未验证事项

- 上述流程来自静态反编译与调用点核对，未在真实 Windows 客户端执行扫码或输入验证码。
- `b`/`c` 只确认了取值来源与计数条件：`b` 为联系人管理器 `+0x50` 容器大小，`c` 为容器中 `+0x210 != 4` 的条目数；其业务含义未由界面或网络抓包进一步确认。
- 二维码中的 `http://www.51nwt.com/api/sc.php` 服务端实现不在样本内；客户端只把 JSON 做 Base64 后放入二维码，扫码网页是否原样展示 `d` 无法从静态客户端证明。
- 计时窗口判定依赖客户端在线时间结算与数据库 `Score` 记录；直接修改数据库或内存的行为未验证，也不属于本报告范围。
