#!/system/bin/sh
# 脚本编写感谢 酷安@阿巴酱
SKIPUNZIP=0

# 安装器输出控制在 8~14 行：标题/说明、设备、结果、一条提示；只有降级或
# 跨通道（stable ↔ ML）时才追加「已安装 → 本次」对比与音量键确认。
# 管理器提供 ui_print（recovery 控制台可见）时优先使用，否则退回 echo。
say()
{
	if type ui_print >/dev/null 2>&1; then
		ui_print "$*"
	else
		echo "$*"
	fi
}

die()
{
	if type abort >/dev/null 2>&1; then
		abort "$*"
	else
		echo "$*" >&2
		exit 1
	fi
}

[ -n "${MODPATH:-}" ] || die "安装失败：MODPATH 未设置 / MODPATH not set"

# SKIPUNZIP=0 时管理器已解压；仅在缺 module.prop 的异常环境兜底解压一次。
if [ ! -f "$MODPATH/module.prop" ]; then
	unzip -o "$ZIPFILE" -x 'META-INF/*' -d "$MODPATH" >/dev/null 2>&1
fi
[ -f "$MODPATH/module.prop" ] || die "安装失败：安装包不完整 / Corrupt package"

modid=`grep '^id=' "$MODPATH/module.prop" | cut -d= -f2- | tr -d '\r'`
modname=`grep '^name=' "$MODPATH/module.prop" | cut -d= -f2- | tr -d '\r'`
modver=`grep '^version=' "$MODPATH/module.prop" | cut -d= -f2- | tr -d '\r'`
modcode=`grep '^versionCode=' "$MODPATH/module.prop" | cut -d= -f2- | tr -d '\r'`
[ -n "$modid" ] || modid=`basename "$MODPATH"`
[ -n "$modname" ] || modname="CRecord Evolution"

# 只发布 arm64；安装器通常注入 ARCH，缺失时跳过检查。
case "${ARCH:-}" in
""|arm64|aarch64) ;;
*) die "仅支持 arm64 设备 / arm64 only" ;;
esac

device=`getprop ro.product.device 2>/dev/null`
android=`getprop ro.build.version.release 2>/dev/null`
[ -n "$android" ] && android="Android $android"
oldmod="/data/adb/modules/$modid"
oldprop="$oldmod/module.prop"
oldlang=`cat "$oldmod/data/lang" 2>/dev/null | tr -d '\r\n'`

# 恢复模式（原位安装）：Magisk/KernelSU 的 installer 在 source customize.sh 之前
# 先 rm -rf 安装目录再解压，此时 $oldmod == $MODPATH、$oldprop 已是本次包，
# 旧版本/通道与旧 data/ 全都读不到。降级/跨通道判定与数据保留在这种模式下
# 不成立，必须明确告知，不能假装已经检查过。
inplace=0
if [ "$oldmod" = "$MODPATH" ]; then
	inplace=1
fi

# 文案语言：升级沿用旧 data/lang，否则跟随系统（顺序与 i18n.go 一致），
# 探测不到时回退英文（与 i18n.go / boot.js 的兜底一致）。
T=en
case "$oldlang" in
zh*) T=zh ;;
en*) T=en ;;
*)
	for p in persist.sys.locale ro.product.locale persist.sys.language; do
		v=`getprop "$p" 2>/dev/null`
		if [ -n "$v" ]; then
			case "$v" in zh*) T=zh ;; *) T=en ;; esac
			break
		fi
	done
	if [ -z "$v" ]; then
		v=`cat /data/property/persist.sys.locale 2>/dev/null | tr -d '\r\n'`
		if [ -n "$v" ]; then
			case "$v" in zh*) T=zh ;; *) T=en ;; esac
		fi
	fi
	;;
esac
L()
{
	if [ "$T" = en ]; then printf '%s' "$2"; else printf '%s' "$1"; fi
}
rule()
{
	say "------------------------------------------------"
}

# 单调时钟（厘秒）按真实时间设截止，不用按键次数折算等待时长。
_rk_now()
{
	read -r _rk_uptime _rk_ignore </proc/uptime || return 1
	_rk_sec=${_rk_uptime%.*}
	_rk_fraction=${_rk_uptime#*.}
	case "$_rk_sec" in ''|*[!0-9]*) return 1 ;; esac
	case "$_rk_fraction" in
	[0-9][0-9]) ;;
	[0-9]) _rk_fraction=${_rk_fraction}0 ;;
	*) return 1 ;;
	esac
	printf '%s\n' "$((_rk_sec * 100 + 1$_rk_fraction - 100))"
}

# 读键结果：UP 继续、DOWN 取消、TIMEOUT 超时取消、UNAVAILABLE 工具不可用。
# 只采纳音量键的 DOWN / 1 / 00000001，其余按键事件继续等待。
_rk_parse()
{
	printf '%s\n' "$1" | awk '
		NF >= 3 && $(NF-2) == "EV_KEY" && $NF ~ /^(DOWN|1|00000001)$/ {
			if ($(NF-1) == "KEY_VOLUMEUP") print "UP"
			if ($(NF-1) == "KEY_VOLUMEDOWN") print "DOWN"
			exit
		}'
}

read_key()
{
	_rk_limit=${1:-30}
	case "$_rk_limit" in ''|*[!0-9]*) _rk_limit=30 ;; esac
	if ! command -v getevent >/dev/null 2>&1 ||
		! command -v timeout >/dev/null 2>&1; then
		printf 'UNAVAILABLE\n'
		return 0
	fi
	_rk_start=`_rk_now` || { printf 'UNAVAILABLE\n'; return 0; }
	_rk_end=$((_rk_start + _rk_limit * 100))
	while :; do
		_rk_current=`_rk_now` || { printf 'UNAVAILABLE\n'; return 0; }
		_rk_left=$((_rk_end - _rk_current))
		if [ "$_rk_left" -le 0 ]; then
			printf 'TIMEOUT\n'
			return 0
		fi
		# timeout 的秒参数可能只接受整数；向上取整后用返回后的时钟复查截止时间。
		_rk_wait=$(((_rk_left + 99) / 100))
		_rk_status=0
		_rk_ev=`timeout "$_rk_wait" getevent -qlc 1 2>/dev/null` || _rk_status=$?
		_rk_current=`_rk_now` || { printf 'UNAVAILABLE\n'; return 0; }
		# BusyBox timeout 会传回 143/137；实际到期与内部 124 都按超时处理。
		if [ "$_rk_status" -eq 124 ] || [ "$_rk_current" -ge "$_rk_end" ]; then
			printf 'TIMEOUT\n'
			return 0
		fi
		case "$_rk_status" in
		0) ;;
		*) printf 'UNAVAILABLE\n'; return 0 ;;
		esac
		[ -n "$_rk_ev" ] || { printf 'UNAVAILABLE\n'; return 0; }
		_rk_choice=`_rk_parse "$_rk_ev"`
		case "$_rk_choice" in
		UP|DOWN) printf '%s\n' "$_rk_choice"; return 0 ;;
		esac
	done
}

say "$modname  v$modver($modcode) · arm64"
say "$(L "用充电会话估算电池健康与容量" "Battery health & capacity from charge sessions")"
rule
say "$(L "设备：" "Device: ")$(L "${device:-未知}" "${device:-unknown}")${android:+ · $android}"

# 安装确认按风险分级：普通升级、同版本重刷、首次安装直接进行（管理器自己
# 已有一次安装确认）；只有「降级」或「stable ↔ ML 跨通道」才要求音量键确认，
# 并显示已安装版本/通道与本次 zip 的对比。
# 应用内安装与恢复模式仍用同一套按键，不按 BOOTMODE/管理器类型跳过。
oldver=""
oldcode=""
oldch=""
if [ -f "$oldprop" ]; then
	oldver=`grep '^version=' "$oldprop" | cut -d= -f2- | tr -d '\r'`
	oldcode=`grep '^versionCode=' "$oldprop" | cut -d= -f2- | tr -d '\r'`
	# stable 包带 updateJson，ML 包在 CI 里删掉该行：这是安装态的可靠通道差异。
	if grep -q '^updateJson=' "$oldprop"; then oldch=stable; else oldch=ml; fi
fi
newch=stable
grep -q '^updateJson=' "$MODPATH/module.prop" || newch=ml

ch_name()
{
	case "$1" in
	ml) L "ML实验版" "ML experimental" ;;
	*) printf 'stable' ;;
	esac
}

need_confirm=0
risk_zh=""
risk_en=""
old_num=0
new_num=0
case "$oldcode" in ""|*[!0-9]*) ;; *) old_num=1 ;; esac
case "$modcode" in ""|*[!0-9]*) ;; *) new_num=1 ;; esac
if [ "$old_num" = 1 ] && [ "$new_num" = 1 ] && [ "$modcode" -lt "$oldcode" ]; then
	need_confirm=1
	risk_zh="降级"
	risk_en="a downgrade"
fi
if [ -n "$oldch" ] && [ "$oldch" != "$newch" ]; then
	if [ "$need_confirm" = 1 ]; then
		risk_zh="降级并切换通道"
		risk_en="a downgrade + channel switch"
	else
		risk_zh="切换通道"
		risk_en="a channel switch"
	fi
	need_confirm=1
fi

if [ "$need_confirm" = 1 ]; then
	say "$(L "已安装：v${oldver:-?}(${oldcode:-?}) $(ch_name "$oldch")" "Installed: v${oldver:-?}(${oldcode:-?}) $(ch_name "$oldch")")"
	say "$(L "本次刷入：v$modver($modcode) $(ch_name "$newch")" "This package: v$modver($modcode) $(ch_name "$newch")")"
	if command -v getevent >/dev/null 2>&1 && command -v timeout >/dev/null 2>&1; then
		say "$(L "检测到$risk_zh（30 秒后取消）" "Detected $risk_en (30s → cancel)")"
		say "$(L "    音量+ 继续安装 / 音量- 取消" "    Volume+ continue / Volume- cancel")"
		_rk_result=`read_key 30`
		case "$_rk_result" in
		UP) ;;
		UNAVAILABLE) say "$(L "读取音量键失败，仍继续安装" "Could not read volume keys; continuing")" ;;
		*) die "$(L "已取消安装" "Installation cancelled")" ;;
		esac
	else
		say "$(L "未检测到按键工具，仍继续安装" "No key tools detected; continuing")"
	fi
fi

say "$(L "正在写入模块…" "Installing module...")"

if [ "$inplace" = 1 ]; then
	say "$(L "恢复模式安装：无法判断降级/跨通道，旧数据不会保留" "In-place install: cannot detect downgrade/channel; previous data will not be kept")"
fi

# /proc/<pid>/stat 的第 22 项是启动时间；去掉可含空格和括号的第二项后，
# 它位于第 20 项。退出的进程和僵尸均不能再写库。2 表示无法确认。
proc_start()
{
	_ps_stat=$(cat "/proc/$1/stat" 2>/dev/null) || {
		[ -d "/proc/$1" ] && return 2
		return 1
	}
	_ps_fields=${_ps_stat##*) }
	[ "$_ps_fields" != "$_ps_stat" ] || return 2
	set -- $_ps_fields
	case "${1:-}" in Z|X|x) return 1 ;; esac
	case "${20:-}" in ''|*[!0-9]*) return 2 ;; esac
	printf '%s\n' "${20}"
}

is_old_exe()
{
	case "$1" in
	"$oldexe"|"$oldexe (deleted)"|"$oldmod/bin/batteryd"|"$oldmod/bin/batteryd (deleted)") return 0 ;;
	*) return 1 ;;
	esac
}

# 只识别旧模块的 daemon 或无参数入口。进程退出、exec 与 PID 复用都可能
# 发生在读取 /proc 期间，因此前后核对启动时间。
collector_identity()
{
	_ci_pid=$1
	_ci_start=$(proc_start "$_ci_pid") || return "$?"
	_ci_exe=$(readlink "/proc/$_ci_pid/exe" 2>/dev/null) || {
		proc_start "$_ci_pid" >/dev/null || return "$?"
		return 2
	}
	is_old_exe "$_ci_exe" || return 1
	# 只把 NUL 变成参数分隔符，保留命令替换通常会去掉的结尾换行。
	_ci_args=$(tr '\n\000' '?\n' 2>/dev/null <"/proc/$_ci_pid/cmdline" && printf '.') || {
		proc_start "$_ci_pid" >/dev/null || return "$?"
		return 2
	}
	case "$_ci_args" in
	*"$proc_arg_sep"*)
		_ci_args=${_ci_args#*"$proc_arg_sep"}
		[ "$_ci_args" = . ] || [ "${_ci_args%%"$proc_arg_sep"*}" = daemon ] || return 1
		;;
	*)
		proc_start "$_ci_pid" >/dev/null || return "$?"
		return 2
		;;
	esac
	_ci_checked=$(proc_start "$_ci_pid") || return "$?"
	[ "$_ci_checked" = "$_ci_start" ] || return 2
	printf '%s:%s\n' "$_ci_pid" "$_ci_start"
}

old_collectors()
{
	# 一次原生扫描，避免为数百个 /proc 条目逐个启动 readlink。
	"$MODPATH/bin/batteryd" upgrade-collectors "$oldmod"
}

old_collector_gone()
{
	_ocg_start=$(proc_start "$oldpid")
	case "$?" in
	0) [ "$oldpid:$_ocg_start" != "$old_identity" ] ;;
	1) return 0 ;;
	*) return 1 ;;
	esac
}

stop_old_collector()
{
	old_identity=$(old_collectors) || return 1
	[ -n "$old_identity" ] || return 0
	[ -f "$oldlock" ] && [ ! -L "$oldlock" ] || return 1
	oldpid=$(cat "$oldlock" 2>/dev/null) || return 1
	case "$oldpid" in ''|0*|*[!0-9]*) return 1 ;; esac
	[ "${old_identity%%:*}" = "$oldpid" ] || return 1
	# 单个已验证的采集器才能停止。PID 文件缺失、过期、有多个进程或身份
	# 改变时交给后续的安装中止路径，避免向无关进程发信号。
	[ "$old_identity" = "$(collector_identity "$oldpid")" ] || return 1
	_old_signaled=0
	if kill -TERM "$oldpid" 2>/dev/null; then _old_signaled=1; fi
	_old_wait=0
	while [ "$_old_wait" -lt 10 ] && ! old_collector_gone; do
		sleep 1
		_old_wait=$((_old_wait + 1))
	done
	if ! old_collector_gone && [ "$old_identity" = "$(collector_identity "$oldpid")" ]; then
		if kill -KILL "$oldpid" 2>/dev/null; then _old_signaled=1; fi
		sleep 1
	fi
	old_collector_gone || return 1
	restart_old=$_old_signaled
}

old_data_quiet()
{
	# 先确认当前路径仍指向已加锁的 inode，再查绕过这把锁的旧采集器。
	[ "$oldlock" -ef /proc/self/fd/9 ] &&
		_remaining=$(old_collectors) && [ -z "$_remaining" ] &&
		[ "$oldlock" -ef /proc/self/fd/9 ]
}

migrate_old_data()
{
	# 函数退出后 shell 恢复描述符，失败恢复时旧服务可以正常重新加锁。
	flock -n 9 2>/dev/null && old_data_quiet || return 3
	mkdir "$tmpdata" 2>/dev/null || return 4
	for entry in "$oldmod/data/"* "$oldmod/data/".[!.]* "$oldmod/data/"..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		case "${entry##*/}" in
		batteryd.lock|battery.db|battery.db-wal|battery.db-shm|battery.db-journal) continue ;;
		esac
		cp -a "$entry" "$tmpdata/" 2>/dev/null || return 4
	done
	old_data_quiet || return 3
	if [ -e "$olddb" ]; then
		say "$(L "正在备份并校验历史数据…" "Backing up and verifying previous data...")"
		"$MODPATH/bin/batteryd" backup "$olddb" "$tmpdata/battery.db" >/dev/null 2>&1 &&
			[ -f "$tmpdata/battery.db" ] || return 4
	fi
	old_data_quiet || return 3
	say "$(L "正在换入已校验的数据…" "Installing the verified data...")"
	rm -rf "$MODPATH/data" 2>/dev/null && mv "$tmpdata" "$MODPATH/data" 2>/dev/null || return 5
}

abort_data_upgrade()
{
	rm -rf "$tmpdata" 2>/dev/null
	if [ "$restart_old" = 1 ] && _remaining=$(old_collectors) && [ -z "$_remaining" ]; then
		if [ -r "$oldmod/service.sh" ]; then
			nohup /system/bin/sh "$oldmod/service.sh" </dev/null >/dev/null 2>&1 &
		else
			nohup "$oldmod/bin/batteryd" daemon </dev/null >/dev/null 2>&1 &
		fi
	fi
	die "$1"
}

kept=0
if [ "$inplace" = 0 ] && [ -d "$oldmod/data" ]; then
	restart_old=0
	proc_arg_sep='
'
	oldlock="$oldmod/data/batteryd.lock"
	olddb="$oldmod/data/battery.db"
	tmpdata="$MODPATH/data.new.$$"
	collector_error=$(L "无法确认旧采集进程已停止，已中止安装" "Could not confirm the previous collector stopped; install aborted")
	oldexe=$(readlink -f "$oldmod/bin/batteryd" 2>/dev/null) || oldexe="$oldmod/bin/batteryd"
	[ -n "$oldexe" ] && command -v flock >/dev/null 2>&1 || die "$collector_error"
	chmod 0755 "$MODPATH/bin/batteryd" 2>/dev/null || die "$collector_error"
	if [ -L "$oldlock" ] || { [ -e "$oldlock" ] && [ ! -f "$oldlock" ]; }; then
		die "$collector_error"
	fi
	say "$(L "正在检查旧采集器是否已停止…" "Checking that the previous collector is stopped...")"
	stop_old_collector || die "$collector_error"
	migration_status=0
	migrate_old_data 9>>"$oldlock" || migration_status=$?
	case "$migration_status" in
	0) kept=1 ;;
	4) abort_data_upgrade "$(L "历史数据备份失败，已中止安装（旧数据未改动）" "Backup of existing data failed; install aborted (previous data untouched)")" ;;
	5) abort_data_upgrade "$(L "写入数据目录失败，已中止安装（旧数据未改动）" "Failed to write data directory; install aborted (previous data untouched)")" ;;
	*) abort_data_upgrade "$collector_error" ;;
	esac
fi

# 只给二进制设权限；不要给 webroot 加 chmod/set_perm。
if type set_perm >/dev/null 2>&1; then
	set_perm "$MODPATH/bin/batteryd" 0 0 0755
else
	chmod 0755 "$MODPATH/bin/batteryd" 2>/dev/null
fi

rule
if [ "$kept" = 1 ]; then
	say "$(L "安装完成 · 旧数据已校验保留 · 重启后生效" "Done · previous data verified & kept · reboot to activate")"
else
	say "$(L "安装完成 · 重启后生效" "Done · reboot to activate")"
fi
say "$(L "提示：重启后可在模块 WebUI 查看数据与诊断" "Tip: open the module WebUI after reboot for data and diagnostics")"
