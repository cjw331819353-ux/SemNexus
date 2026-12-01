import type { ThemeConfig } from "antd";

/**
 * 設計令牌（全站唯一來源）。
 *
 * - 背景：淡藍白；主色：藍紫；極光輔助色：淺紫 / 淡粉 / 淺青 / 淡青綠，只用於局部重點。
 * - 狀態色：成功 / 警告 / 風險三者色相分明，且在淺色背景上保持足夠對比。
 * - 圓角：一套尺度，按元件大小選級距；同類元件同圓角。
 * - 間距：容器內距 24px，卡片間距 16px。
 * - 控制項：同一操作列的輸入框、下拉、按鈕統一高度（controlHeight）。
 */
export const tokens = {
  bg: "#f5f7fc",
  surface: "#ffffff",
  surfaceMuted: "#f0f3fa",
  border: "#e3e8f3",
  primary: "#5b6cff",
  primarySoft: "#eceeff",
  text: "#1d2238",
  textSecondary: "#5b6180",
  textTertiary: "#8d93ad",
  success: "#18925f",
  warning: "#c27803",
  danger: "#d14343",
  info: "#2f7fd8",
  aurora: {
    lavender: "#c9c2ff",
    pink: "#ffd1e6",
    cyan: "#a8e6f0",
    mint: "#b4ead7",
  },
  radius: { sm: 6, md: 10, lg: 14, xl: 18 },
  space: { container: 24, gap: 16 },
  shadow: {
    card: "0 1px 2px rgba(29, 34, 56, 0.04), 0 4px 14px rgba(91, 108, 255, 0.06)",
    raised: "0 2px 6px rgba(29, 34, 56, 0.06), 0 10px 28px rgba(91, 108, 255, 0.10)",
  },
  controlHeight: 34,
} as const;

/** Ant Design 主題：把上面的令牌映射到組件庫。 */
export const antdTheme: ThemeConfig = {
  token: {
    colorPrimary: tokens.primary,
    colorSuccess: tokens.success,
    colorWarning: tokens.warning,
    colorError: tokens.danger,
    colorInfo: tokens.info,
    colorBgLayout: tokens.bg,
    colorBgContainer: tokens.surface,
    colorBorder: tokens.border,
    colorBorderSecondary: tokens.border,
    colorText: tokens.text,
    colorTextSecondary: tokens.textSecondary,
    colorTextTertiary: tokens.textTertiary,
    borderRadius: tokens.radius.md,
    borderRadiusSM: tokens.radius.sm,
    borderRadiusLG: tokens.radius.lg,
    controlHeight: tokens.controlHeight,
    fontSize: 14,
    fontFamily:
      '-apple-system, BlinkMacSystemFont, "PingFang TC", "PingFang SC", "Microsoft JhengHei", "Segoe UI", Roboto, sans-serif',
    boxShadowTertiary: tokens.shadow.card,
  },
  components: {
    Layout: { siderBg: tokens.surface, headerBg: "transparent", bodyBg: tokens.bg },
    Menu: {
      itemBg: tokens.surface,
      itemSelectedBg: tokens.primarySoft,
      itemSelectedColor: tokens.primary,
      itemBorderRadius: tokens.radius.md,
      itemMarginInline: 10,
    },
    Card: { borderRadiusLG: tokens.radius.lg, paddingLG: 20 },
    Modal: { borderRadiusLG: tokens.radius.xl },
    Drawer: { paddingLG: 24 },
    Table: { headerBg: tokens.surfaceMuted, borderRadius: tokens.radius.lg },
    Tag: { borderRadiusSM: tokens.radius.sm },
  },
};
