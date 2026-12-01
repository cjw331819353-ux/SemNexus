import {
  ApartmentOutlined,
  ApiOutlined,
  AuditOutlined,
  BookOutlined,
  DashboardOutlined,
  ExperimentOutlined,
  FileTextOutlined,
  ImportOutlined,
  TeamOutlined,
  LogoutOutlined,
} from "@ant-design/icons";
import { Button, Layout, Menu, Space, Tag } from "antd";
import { Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { AccountGate } from "./components/AccountGate";
import { roles, type Account } from "./api/account";
import Accounts from "./pages/Accounts";
import DashboardPage from "./pages/Dashboard";
import DataSourcesPage from "./pages/DataSources";
import DomainsPage from "./pages/Domains";
import ImportPage from "./pages/Import";
import PlaygroundPage from "./pages/Playground";
import SuggestionsPage from "./pages/Suggestions";
import TermsPage from "./pages/Terms";

const MENU = [
  { key: "/", icon: <DashboardOutlined />, label: "概覽" },
  { key: "/playground", icon: <ExperimentOutlined />, label: "語義調試" },
  { key: "/terms", icon: <BookOutlined />, label: "術語與黑話" },
  { key: "/domains", icon: <ApartmentOutlined />, label: "業務域 / 主題域" },
  { key: "/datasources", icon: <ApiOutlined />, label: "數據源" },
  { key: "/import", icon: <ImportOutlined />, label: "映射導入" },
  { key: "/suggestions", icon: <AuditOutlined />, label: "建議審核" },
];

/** 登入狀態決定路由可見性；帳號或角色改變時會重新建立業務頁面的狀態。 */
export default function App() {
  return <AccountGate>{(account, logout) =>
    <Console key={account.id + account.role} account={account} logout={logout} />
  }</AccountGate>;
}

/** 已登入的應用外殼，在工具列標示目前身分，管理員另有帳號管理入口。 */
function Console({ account, logout }: { account: Account; logout: () => Promise<void> }) {
  const nav = useNavigate();
  const loc = useLocation();
  const menu = account.role === "admin" ? [...MENU, { key: "/accounts", icon: <TeamOutlined />, label: "帳號管理" }] : MENU;
  const selected = menu.find((m) => m.key !== "/" && loc.pathname.startsWith(m.key))?.key ?? "/";

  return (
    <Layout style={{ minHeight: "100vh" }}>
      <Layout.Sider width={224} theme="light" style={{ borderRight: "1px solid var(--border)" }}>
        <div className="brand">
          <div className="brand-mark" />
          SemNexus
        </div>
        <div style={{ padding: "0 20px 12px" }}>
          <div className="aurora-bar" />
        </div>
        <Menu mode="inline" selectedKeys={[selected]} items={menu} onClick={(e) => nav(e.key)} />
      </Layout.Sider>
      <Layout>
        <Layout.Header
          style={{ display: "flex", justifyContent: "flex-end", alignItems: "center", gap: 12, padding: "0 24px" }}
        >
          <Button icon={<FileTextOutlined />} href="/docs" target="_blank">
            API 文檔
          </Button>
          <Space><span>{account.display_name}</span><Tag>{roles[account.role]}</Tag></Space>
          <Button icon={<LogoutOutlined />} onClick={logout}>登出</Button>
        </Layout.Header>
        <Layout.Content>
          <Routes>
            <Route path="/" element={<DashboardPage />} />
            <Route path="/playground" element={<PlaygroundPage />} />
            <Route path="/terms" element={<TermsPage />} />
            <Route path="/domains" element={<DomainsPage />} />
            <Route path="/datasources" element={<DataSourcesPage canConfigure={account.role === "admin"} />} />
            {account.role === "admin" && <Route path="/accounts" element={<Accounts currentID={account.id} />} />}
            <Route path="/import" element={<ImportPage />} />
            <Route path="/suggestions" element={<SuggestionsPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
