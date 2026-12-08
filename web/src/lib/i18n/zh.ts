// 唯一界面文案表（U.15-R5、W.10 §4.2–§4.4）。
// 每个值必须是一行内的单引号字符串字面量，便于字体子集扫描（U.04-R2）。
export const zh = {
  // ── common. 通用（W.10）──
  'common.ok': '确定',
  'common.cancel': '取消',
  'common.retry': '重试',
  'common.save': '保存',
  'common.delete': '删除',
  'common.undo': '撤销',
  'common.view': '查看',
  'common.copyDetails': '复制错误详情',
  'common.openSettings': '打开设置',
  'common.unknown': '未知',
  'common.loadingWhat': '正在加载{what}…',
  'common.net.network': '与 Anywhere Door 的连接已断开。连接恢复后再试',
  'common.net.timeout': '服务没有及时响应。稍后重试',
  'common.net.aborted': '已取消',
  'common.scopeGone': '那一层已经不存在了',

  // ── fmt. 格式化（W.10）──
  'fmt.justNow': '刚刚',
  'fmt.minAgo': '{n} 分钟前',
  'fmt.hourAgo': '{n} 小时前',
  'fmt.dayAgo': '{n} 天前',
  'fmt.yesterday': '昨天',
  'fmt.zone': '（UTC{offset}）',
  'fmt.wan': '{n} 万',
  'fmt.yi': '{n} 亿',
  'fmt.lt1s': '<1 秒',
  'fmt.sec': '{n} 秒',
  'fmt.minSec': '{m} 分 {s} 秒',
  'fmt.hourMin': '{h} 小时 {m} 分',

  // ── shell. 外壳与启动（W.02）──
  'shell.narrowScreen': '窗口太窄，建议加宽到 900 以上使用',
  // prettier-ignore
  'shell.unauthorized': 'Anywhere Door 已重新启动或访问凭证已更换。请回到启动 Anywhere Door 时打开的地址，或在命令行运行 anydoorctl open。',
  'shell.titlePending': '（待审批）',

  // ── shortcut. 快捷键说明（W.02.04）──
  'shortcut.palette.open': '打开命令面板',
  'shortcut.center.open': '打开中心窗口',
  'shortcut.run.start': '开始运行',
  'shortcut.estop.trigger': '紧急停止',
  'shortcut.ls.toggle': '收展左侧栏',
  'shortcut.rs.toggle': '收展右侧栏',
  'shortcut.rs.insp': '打开属性页',
  'shortcut.focus.toggle': '切换专注模式',
  'shortcut.lib.search': '搜索节点库',
  'shortcut.help.keys': '快捷键速查',
  'shortcut.session.prev': '上一个会话',
  'shortcut.session.next': '下一个会话',
  'shortcut.session.new': '新建会话',
  'shortcut.tool.select': '选择工具',
  'shortcut.tool.pan': '平移工具',
  'shortcut.tool.pan.hold': '按住平移画布',
  'shortcut.node.quickAdd': '快速添加节点',
  'shortcut.sel.delete': '删除选中项',
  'shortcut.sel.all': '全选本层',
  'shortcut.sel.duplicate': '创建副本',
  'shortcut.clip.copy': '复制选中项',
  'shortcut.clip.paste': '粘贴',
  'shortcut.group': '打包为子图',
  'shortcut.ungroup': '解散子图',
  'shortcut.undo': '撤销',
  'shortcut.redo': '重做',
  'shortcut.view.fit': '适应画布',
  'shortcut.view.focusSel': '聚焦选中项',
  'shortcut.layout.tidy': '整理布局',
  'shortcut.node.rename': '重命名节点',
  'shortcut.sel.move': '微调位置',
  'shortcut.sel.moveFar': '大步移动位置',
  'shortcut.focus.nextNode': '聚焦下一个节点',
  'shortcut.focus.prevNode': '聚焦上一个节点',
  'shortcut.link.keyboard': '键盘连线',
  'shortcut.menu.context': '打开右键菜单',
  'shortcut.nest.peek': '预览子图',
  'shortcut.nest.enter': '进入子图',
  'shortcut.nest.up': '返回上一层',
  'shortcut.canvas.escape': '取消选中或返回上一层',
  'shortcut.composer.send': '发送消息',
  'shortcut.composer.newline': '换行',
  'shortcut.composer.editLast': '编辑上一条消息',
  'shortcut.composer.blur': '退出对话框输入',

  // ── ops. Op 层与预检（W.05 / W.10）──
  'ops.precheck.readonly': '离线或只读时不能修改图',
  'ops.precheck.frozen': '「{label}」已冻结。先解除冻结再修改',
  'ops.precheck.paramLocked': '这个参数由节点类型固定，不能修改',
  'ops.precheck.unknownType': '找不到节点类型「{type}」。它所在的包可能已停用',
  'ops.precheck.noPort': '这个端口已经不存在了',
  'ops.precheck.direction': '只能从输出端口连到输入端口',
  'ops.precheck.crossScope': '只能连接同一层里的节点',
  'ops.precheck.cycle': '环只能通过循环节点形成',
  'ops.precheck.duplicateEdge': '这两个端口已经连着了',
  'ops.precheck.groupInvalid': '先选中同一层里至少 2 个节点',
  'ops.precheck.labelLength': '显示名要在 1–80 个字之间',
  'ops.precheck.tooManyTags': '标签最多 16 个',
  'ops.precheck.replaces': '将替换原连线',
  'ops.merged': '已和最新版本合并',
  'ops.mergedGone': '已和最新版本合并，其中有的对象已被删除，已放弃',
  'ops.proposed': '这处修改已转为提议',
  'ops.nodeLocked': '节点已锁定',
  'ops.unlock': '解锁',
  'ops.rejected': '修改没有保存：{message}',
  'ops.serverError': '程序出了问题，已记录',
  'ops.dependencyDropped': '有 {n} 处修改依赖的对象已被删除，已撤回',
  'ops.history.conflictFirst': '请先处理冲突',
  'ops.history.failed': '撤销失败：{message}',

  // ── canvas. 画布引擎（W.06）──
  'canvas.aria.root': '画布',
  'canvas.aria.roledesc': '画布',
  'canvas.hovercard.reason': '理由',
  'canvas.hovercard.time': '时间',
  'canvas.hovercard.actor': '操作者',
  // W.06.03 节点、控件、便签（K453）
  'canvas.node.aria': '{name}，{ins} 个输入，{outs} 个输出 {state}',
  'canvas.node.unknownType': '未知节点类型',
  'canvas.node.count': '{n} 个节点',
  'canvas.node.vars': '{n} 个变量',
  'canvas.node.round': '第 {cur} / {max} 轮',
  'canvas.node.last': '上次',
  'canvas.node.cached': '缓存',
  'canvas.node.lockUser': '只有你能修改',
  'canvas.node.thumbHint': '点击预览 · 双击进入',
  'canvas.node.state.queued': '排队中',
  'canvas.node.state.running': '运行中',
  'canvas.node.state.waiting': '等待审批',
  'canvas.node.state.done': '已完成',
  'canvas.node.state.failed': '失败',
  'canvas.node.state.cancelled': '已取消',
  'canvas.node.state.skipped': '已跳过',
  'canvas.node.state.cached': '缓存',
  'canvas.node.act.approve': '批准',
  'canvas.node.act.deny': '驳回',
  'canvas.node.act.rerun': '从这里重跑',
  'canvas.node.act.details': '查看详情',
  'canvas.widget.boundFrom': '由上游「{name}」提供',
  'canvas.widget.locked': '这个参数已锁定，不能修改',
  'canvas.widget.previewPrompt': '预览最终提示词',
  'canvas.widget.varsOnBlur': '失焦后更新变量端口',
  'canvas.note.tooLong': '便签最多 {max} 字',
  // W.06.04 连线（K457）
  'canvas.edge.aria': '{from} 的 {fromPort} 连到 {to} 的 {toPort}',

  // ── top. 顶部条（W.07.01）──

  // ── ls. 左侧栏（W.07.02）──

  // ── insp. 右侧栏：属性（W.07.03）──

  // ── chat. 右侧栏：对话（W.07.04）──

  // ── mon. 右侧栏：监控（W.07.05）──

  // ── dock. 停靠栏与浮动面板（W.07.06）──

  // ── comp. 底部对话框（W.07.07）──

  // ── float. 浮动回复（W.07.08）──

  // ── appr. 审批卡片（W.07.09）──

  // ── notice. 提示、横幅与通知中心（W.07.10）──

  // ── menu. 右键菜单与命令面板（W.07.11）──

  // ── ui. 基础组件库（W.08 / W.10）──
  'ui.close': '关闭',
  'ui.clear': '清空',
  'ui.loading': '加载中',
  'ui.decrease': '减少',
  'ui.increase': '增加',
  'ui.locked': '已锁定',
  'ui.max': '最大为 {n}',
  'ui.min': '最小为 {n}',
  'ui.noMatch': '没有匹配的选项',
  'ui.filter': '筛选',
  'ui.submenu': '展开子菜单',
  'ui.menu': '菜单',
  'ui.ai': 'AI',

  // ── home. 会话首页与空状态（W.09.01）──

  // ── center. 中心窗口外壳（W.09.02）──

  // ── set. 设置（W.09.02）──

  // ── lib. 资源库（W.09.02）──

  // ── welcome. 首次引导（W.09.03）──

  // ── tour. 画布导览（W.09.03）──

  // ── pkg. 包（W.09.04）──

  // ── conn. 连接（W.09.04）──

  // ── hist. 运行历史与回放（W.09.05）──
} as const satisfies Record<string, string>;
