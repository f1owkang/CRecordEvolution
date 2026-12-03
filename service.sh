#!/system/bin/sh
# 等 Android 启动完成后启动 batteryd；异常退出按退避自动重启。
#
# 退出码约定（与 cmd/batteryd 对齐）：
#   0        正常退出或已有实例持有单实例锁 → 不再拉起（避免与在跑的实例打架）
#   130/137/143  被信号结束（升级安装器、管理器停止、OOM）→ 不重启，交给管理器
#   其它     结算连续失败触发的 fatalf / 崩溃 → 退避后重启
# 退避从 5s 起翻倍至 300s 封顶；进程连续存活 ≥10 分钟则退回 5s。
MODDIR=${0%/*}
while [ "$(getprop sys.boot_completed)" != "1" ]; do
	sleep 2
done

log()
{
	[ -d "$MODDIR/data" ] || mkdir -p "$MODDIR/data" 2>/dev/null
	echo "[$(date '+%m-%d %H:%M:%S' 2>/dev/null)] [守护] $*" >>"$MODDIR/data/batteryd.log" 2>/dev/null
}

delay=5
while :; do
	# 模块被卸载/二进制缺失时安静退出，不留常驻空转进程。
	[ -x "$MODDIR/bin/batteryd" ] || exit 0
	start=`date +%s 2>/dev/null`
	"$MODDIR/bin/batteryd" daemon
	code=$?
	case "$code" in
	0) exit 0 ;;
	130|137|143) exit 0 ;;
	esac
	end=`date +%s 2>/dev/null`
	ran=0
	case "${start:-x}${end:-x}" in
	*[!0-9]*) ;;
	*) [ -n "$start" ] && [ -n "$end" ] && ran=$((end - start)) ;;
	esac
	[ "$ran" -ge 600 ] && delay=5
	log "batteryd 退出码 $code（本次运行 ${ran}s），${delay}s 后重启"
	sleep "$delay"
	delay=$((delay * 2))
	[ "$delay" -gt 300 ] && delay=300
done
