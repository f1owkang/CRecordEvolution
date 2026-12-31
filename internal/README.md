# internal 包边界

`cmd/batteryd` 是主程序装配层；下列包不依赖数据库与主程序，除 `internal/device` 做设备节点 I/O 外均为纯函数。

## 包职责

| 包 | 职责 | 约束 |
| :-- | :-- | :-- |
| `internal/sampling` | 自适应采样间隔策略 | 纯函数；不 import `database/sql`、`os`、sysfs |
| `internal/quality` | 四路容量互检/分维度质量评价 | 纯函数；不读库、不读 sysfs、不落事件 |
| `internal/analysis/trend` | Theil-Sen + Mann-Kendall 趋势判断（自相关与两平台阶跃修正） | 纯统计；输入 `[]Point`，不依赖仓储类型 |
| `internal/analysis/ccseg` | 准恒流段识别 | 纯函数；输入采样行，不依赖仓储 |
| `internal/analysis/ica` | ICA 主峰追踪 | 纯数值；搜索域由 `InitVoltage` 注入 |
| `internal/analysis/ccct` | CCCT 穿窗时长特征 | 纯函数；窗口由 `InitVoltage` 注入 |
| `internal/analysis/midwin` | 中段分窗容量聚合 | 纯函数；窗口由调用方传入，段界为包内常量 |
| `internal/calibration` | 电流/电量计/温度量纲归一 | 纯函数；不读 sysfs、不写库 |
| `internal/device` | power_supply 设备级节点发现/读取 | 纯 I/O；不依赖数据库/估算 |

`cmd/batteryd` 通过类型别名与薄包装复用这些包（`FitTrend`、`AssessQuality`、
`MidImplied`、`DetectCCSegs`、`NormTempC` 等），调用点与测试保持原名。

## 依赖规则

- 除 `internal/device` 外，上述包不得 import `database/sql`、`os`、`path/filepath`
  等 I/O 依赖；所有包都不得 import `cmd/batteryd`（无循环）。
- 估算器只依赖 `KVStore` 接口，不直接持有 `*Store`。
- 查询路径（`json`/`history`/`diag`/`session`）只调用只读 Store 方法，不触发
  迁移/修复/事件写入。
- 设备树/设计容量裁决、内阻回归、放电/会话状态机等与存储强耦合的逻辑保留在
  `cmd/batteryd`，通过只读/事务边界对外提供服务。
