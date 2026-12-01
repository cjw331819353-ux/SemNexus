/** 管理端帳號的角色沿用業務 API 的四級授權順序。 */
export const roles = { reader: "讀者", writer: "編輯者", reviewer: "審核者", admin: "管理員" } as const;
export type Role = keyof typeof roles;

export interface Account {
  id: string;
  username: string | null;
  display_name: string;
  issuer: string | null;
  subject: string | null;
  role: Role;
  enabled: boolean;
  ready: boolean;
}

export interface Session {
  user: Account | null;
  csrf_token: string;
  sso_enabled: boolean;
}
