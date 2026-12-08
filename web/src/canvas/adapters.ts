// W.06.01 §4.1：把 W.02.04 的快捷键注册表、W.02.03 的主题控制器适配成引擎依赖（CanvasKeys、ThemeHooks）。
import type { ShortcutId, ShortcutRegistryApi } from '@/shell/keys/registry';
import type { ThemeControllerApi } from '@/shell/theme/themeController';
import type { CanvasKeys, CanvasShortcutId, ThemeHooks } from './core/types';

// 编译期校验：画布快捷键编号必须都是注册表里的编号
const asShortcut = (id: CanvasShortcutId): ShortcutId => id satisfies ShortcutId;

export function adaptKeys(k: ShortcutRegistryApi): CanvasKeys {
  return {
    on: (id, h, o) => k.on(asShortcut(id), h, o),
    label: (id) => k.label(asShortcut(id)),
    overlay: (kind, h) => k.pushOverlay(kind, h),
  };
}

export function adaptTheme(c: ThemeControllerApi): ThemeHooks {
  return {
    reducedMotion: () => c.get().reducedMotion,
    subscribe: (fn) =>
      c.subscribe((_s, changed) => {
        fn(changed);
      }),
  };
}
