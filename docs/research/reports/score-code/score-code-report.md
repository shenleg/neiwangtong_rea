# 内网通客户端积分码算法逆向分析报告

本文记录对 Windows 客户端积分码（“加积分码”）算法的静态逆向分析、正向生成与反向解析示例。所有示例使用人工合成的积分ID和积分数量，不包含真实客户端数据或真实积分码。

## 1. 结论

- **积分码格式**：64 位十六进制字符串（不区分大小写），解析为 32 字节密文。
- **加密算法**：AES-256，使用固定密钥 `rdnRk8FezbqVDOGAHL520ymb1jWEoA60`（32 字节 ASCII），在标准 AES 之上做了两层自定义块变换。
- **积分码绑定积分ID**：解密载荷中带有一个 4 字节字段，格式化为 8 位小写十六进制后必须等于当前客户端显示的积分ID；例外是该字段为 `00000000` 时跳过积分ID比较，相当于通用码。
- **一次性判断**：兑换成功后把该码附带的 16 字节 `CodeId`（格式化为 32 位十六进制）写入本地数据库 `SylCode` 表的 `CodeId` 列；重复提交会提示“积分码已添加过”。
- **单码积分上限**：积分数量为 4 字节大端无符号整数，静态分析未发现额外金额上限，理论上最大为 `0xFFFFFFFF = 4,294,967,295`。
- **积分ID派生**：客户端显示积分ID来自内部标识字符串的两次 MD5 变换，取第二次结果的最后 8 位十六进制字符。

## 2. 样本与工具

- 原始安装包：`/home/collin/nwt.exe`，SHA-256 `f3ae30f50322c3811efc93554cfa6f39ae7c0cb7d1256deda4ad0c54ad56d456`。
- 安装包类型：Inno Setup 5.2.3 安装包；解包后主程序为 `ShiYeLine.exe`（ImageBase `0x400000`，x86 PE32）。
- 主程序 SHA-256：`e7caef3fe744f9fe6ba90dd1d53b7e64241cb54020a8bf37be5e756e2fe881b1`。
- 分析工具：REA 7.2.0 + Ghidra 12.2（CLI 调用）。
- 分析范围：仅静态反编译与代码路径核对；文中的示例积分码经过独立算法的正反向闭环校验，尚未在真实 Windows 客户端中执行兑换验证。

## 3. 关键入口与调用链

| 地址 | 函数/用途 | 说明 |
|---|---|---|
| `0x4668a0` | `CScoreCodeDialog` 构造 | 加载 `ScoreCodeDialog.xml`，绑定“加积分码”对话框 |
| `0x466980` | 对话框确认处理 | 空输入提示 `IDS_SCORE_CODE_EMPTY`，调用 `0x5ee930` |
| `0x5ee930` | 积分码校验核心 | 校验长度、解密、检查积分ID、查重、加积分/更新免广告状态 |
| `0x593a20` | 解析积分码十六进制 | 将 64 个十六进制字符按每两个字符转成一个字节，共 32 字节 |
| `0x8b49c0` | AES-256 密钥扩展 | 以固定密钥生成 14 轮轮密钥 |
| `0x8b4c10` | AES 单块加解密 | 使用标准 AES S-box/T-table |
| `0x8b56b0` | CBC 封装 | 按 16 字节块进行流式模式处理，支持指定 IV 缓冲区 |
| `0x5edac0` | 积分ID生成 | 对内部标识做两次 MD5，取子串得到 8 位十六进制积分ID |
| `0x593e10` | 4 字节转 8 位十六进制 | 按 `%02x` 逐字节格式化 |
| `0x593ad0` | 16 字节转 32 位十六进制 | 生成数据库中的 `CodeId` |
| `0x631fd0` | 查询 `SylCode` 表 | 判断 `CodeId` 是否已添加 |
| `0x631e50` | 写入 `SylCode` 表 | 记录已添加的 `CodeId` |

对话框 XML 中积分码输入框的 `Limit` 为 128，但校验函数 `0x5ee930` 在 `0x5ee97d` 实际要求字符串长度为 `0x40=64` 个字符。

校验返回值：

- `1`：无效积分码（包括长度不为 64、魔数不符、积分ID不匹配；积分ID字段为 `00000000` 时跳过ID比较）
- `2`：积分码已添加过（`CodeId` 已存在）
- `0`：成功

## 4. 加解密流程

### 4.1 密文解码

设输入 64 位十六进制解析出的 32 字节为 `C0 || C1`，每块 16 字节：

```text
P0 = AES256_Dec(K, C0)
P1 = AES256_Dec(K, C1) XOR C0
Q0 = AES256_Dec(K, P0) XOR P1
```

对应校验函数中的调用：

1. 以全零 16 字节为初始 IV，对 32 字节密文执行 AES-256 解密，得到 `P0 || P1`；
2. 将 `P1` 复制为 IV，再对 `P0` 执行一次 16 字节 AES-256 解密，得到 `Q0`；
3. `P1` 保留在缓冲区后半段，用作 `CodeId`。

其中 `K` 为 ASCII 字符串 `rdnRk8FezbqVDOGAHL520ymb1jWEoA60` 的 32 字节。

### 4.2 解密后的载荷布局

`Q0` 的 16 字节布局：

| 偏移 | 长度 | 字段 | 校验方式 |
|---|---:|---|---|
| `0x00` | 4 | 未使用字段 | 校验代码不读取，可随机填充 |
| `0x04` | 4 | 魔数 | 大端 `uint32`；`0x8A19B74F` 表示积分码，`0x8A19B75F` 表示免广告码 |
| `0x08` | 4 | 积分ID | 4 个字节按 `%02x` 拼成 8 位十六进制，必须等于当前客户端显示的积分ID；为 `00000000` 时跳过比较 |
| `0x0c` | 4 | 积分数量 | 大端 `uint32` |

`P1`（16 字节）在数据库中以 32 位十六进制字符串作为 `CodeId` 用于一次性判断。

### 4.3 积分ID生成

当上下文需要从内部标识字符串计算积分ID时，流程为：

```text
h1 = MD5_hex(内部标识的 UTF-8 字节)              # 32 位小写十六进制
h2 = MD5_hex(h1 前 16 个字符的 UTF-16LE 字节)    # 32 位小写十六进制
积分ID = h2[24:32]                              # 最后 8 位十六进制字符
```

客户端界面“我的积分”/“购买积分码”窗口显示的就是这里的 8 位积分ID。生成积分码时直接使用界面显示的积分ID即可，无需回推内部标识字符串。

### 4.4 一次性与分支

校验通过后：

- 先查询本地 `SylCode` 表是否已有对应 `CodeId`；存在则返回 `2`，提示已添加过；
- 魔数为 `0x8A19B74F` 时，把 `amount` 加到 64 位积分余额并把该 `CodeId` 写入 `SylCode` 表，返回 `0`；
- 魔数为 `0x8A19B75F` 时，走免广告码分支（设置/比较免广告状态），不是积分增加分支；该分支不写入 `SylCode` 表，详细分析见 `adfree-code-report.md`。

## 5. 正向生成与反向解析示例

### 5.1 正向生成

设 `P1` 为随机 16 字节，`Q0` 按字段布局组装，则正向加密公式为：

```text
P0 = AES256_Enc(K, Q0 XOR P1)
C0 = AES256_Enc(K, P0)
C1 = AES256_Enc(K, P1 XOR C0)
积分码 = hex(C0 || C1)
```

Python 示例（依赖 `cryptography`）：

```python
import os
import struct
from cryptography.hazmat.primitives.ciphers import Cipher, algorithms, modes

KEY = b"rdnRk8FezbqVDOGAHL520ymb1jWEoA60"

def aes_enc(data: bytes) -> bytes:
    enc = Cipher(algorithms.AES(KEY), modes.ECB()).encryptor()
    return enc.update(data) + enc.finalize()

def aes_dec(data: bytes) -> bytes:
    dec = Cipher(algorithms.AES(KEY), modes.ECB()).decryptor()
    return dec.update(data) + dec.finalize()

def xor(a: bytes, b: bytes) -> bytes:
    return bytes(x ^ y for x, y in zip(a, b))

def make_score_code(score_id_hex: str, amount: int) -> str:
    """生成绑定指定积分ID和积分数量的 64 位十六进制积分码。"""
    score_id = bytes.fromhex(score_id_hex)
    assert len(score_id) == 4
    assert 0 <= amount <= 0xFFFFFFFF

    q0 = (
        os.urandom(4)                    # 未校验字段
        + struct.pack(">I", 0x8A19B74F)  # 魔数
        + score_id                       # 8 位积分ID对应的 4 字节
        + struct.pack(">I", amount)      # 积分数量
    )
    p1 = os.urandom(16)
    p0 = aes_enc(xor(q0, p1))
    c0 = aes_enc(p0)
    c1 = aes_enc(xor(p1, c0))
    return (c0 + c1).hex()
```

### 5.2 反向解析

```python
def decode_score_code(code_hex: str) -> dict:
    """解析积分码并返回魔数、积分ID、积分数量和 CodeId。"""
    raw = bytes.fromhex(code_hex)
    assert len(raw) == 32
    c0, c1 = raw[:16], raw[16:]
    p0 = aes_dec(c0)
    p1 = xor(aes_dec(c1), c0)
    q0 = xor(aes_dec(p0), p1)
    return {
        "magic": struct.unpack(">I", q0[4:8])[0],
        "score_id": q0[8:12].hex(),
        "amount": struct.unpack(">I", q0[12:16])[0],
        "code_id": p1.hex(),
    }
```

### 5.3 固定合成测试向量

使用合成的积分ID `1a2b3c4d` 和积分数量 `12345`，固定随机字段如下：

```text
Q0       = b3bea6b5 8a19b74f 1a2b3c4d 00003039
P1       = 32a8e3234578badfc733e61c309457da
P0       = da940532b62dbb2d54e4cee761a6f23c
C0       = a796f6ea5807fbd4c90fe045b7661240
C1       = df88da3010ccc94735b929c7386e5aff
积分码   = a796f6ea5807fbd4c90fe045b7661240df88da3010ccc94735b929c7386e5aff
```

反向解析结果：

```text
magic    = 0x8A19B74F
score_id = 1a2b3c4d
amount   = 12345
code_id  = 32a8e3234578badfc733e61c309457da
```

该向量为人工合成的算法验证样例，不对应任何真实客户端积分ID，也未在真实客户端执行兑换。

## 6. 边界与未验证事项

- **本地一次性**：`CodeId` 查重逻辑在客户端本地数据库 `SylCode` 表，静态分析未发现该路径向服务器核对 `CodeId`；清除/重建本地数据后的行为未实测。
- **与扫码积分码区分**：客户端另有扫码/四位验证码相关路径，使用 HTTP 接口（如 `getcode.php`），与本文“添加积分码”使用的 64 位离线积分码不同。
- **金额范围**：积分数量按 32 位无符号大端整数读取，单码上限为 `4294967295`；余额本身以 64 位无符号整数保存，可累加多个积分码。
- **积分ID来源**：积分ID的两次 MD5 规则已由 `0x5edac0` 还原；其前一级内部标识来自客户端本机初始化（`0x5f2760` 等），本文未继续分析该内部标识的完整生成算法。
- **未执行真实客户端**：本文只完成静态分析和合成数据上的正反向校验，不构成真实客户端兑换成功证据。
