// 构建期全局常量的类型声明（W.04.01 实施卡）。值由 web/vite.config.ts 的 define 注入。

/** 前端构建版本：与响应头 X-Anydoor-Version 比较（B.03.01 §5） */
declare const __HX_VERSION__: string;

/** 性能构建开关：vite --mode perf 时为 true，其余为 false（W.11 §4.2，W.06.01 §6.5） */
declare const __HX_PERF__: boolean;
