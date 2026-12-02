import {
  ApartmentOutlined,
  ClusterOutlined,
  HistoryOutlined,
  ApiOutlined,
  AuditOutlined,
  BookOutlined,
  DashboardOutlined,
  ExperimentOutlined,
  FileTextOutlined,
  ImportOutlined,
  TeamOutlined,
  LogoutOutlined,
  MenuOutlined,
} from "@ant-design/icons";
import { Button, Drawer, Layout, Menu, Space, Tag } from "antd";
import { useState } from "react";
import { Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { DomainCatalog } from "./components/DomainSelect";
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
import EntityModels from "./pages/EntityModels";
import Releases from "./pages/Releases";

const MENU = [
  { key: "/", icon: <DashboardOutlined />, label: "概覽" },
  { key: "/playground", icon: <ExperimentOutlined />, label: "語義調試" },
  { key: "/terms", icon: <BookOutlined />, label: "術語與黑話" },
  { key: "/models", icon: <ClusterOutlined />, label: "實體模型" },
  { key: "/releases", icon: <HistoryOutlined />, label: "語義發布" },
  { key: "/domains", icon: <ApartmentOutlined />, label: "業務域 / 主題域" },
  { key: "/datasources", icon: <ApiOutlined />, label: "數據源" },
  { key: "/import", icon: <ImportOutlined />, label: "清單導入" },
  { key: "/suggestions", icon: <AuditOutlined />, label: "建議審核" },
];

/** 登入狀態決定路由可見性；帳號或角色改變時會重新建立業務頁面的狀態。 */
export default function App() {
  return <AccountGate>{(account, logout) =>
    <DomainCatalog key={account.id + account.role}><Console account={account} logout={logout} /></DomainCatalog>
  }</AccountGate>;
}

/** 已登入的應用外殼，在工具列標示目前身分，管理員另有帳號管理入口。 */
function Console({ account, logout }: { account: Account; logout: () => Promise<void> }) {
  const nav = useNavigate();
  const loc = useLocation();
  const [mobileNav, setMobileNav] = useState(false);
  const writable = account.role !== "reader";
  const reviewer = account.role === "reviewer" || account.role === "admin";
  const menu = MENU.filter((item) => writable || item.key !== "/suggestions")
    .map((item) => !writable && item.key === "/import" ? { ...item, label: "審核批次" } : item);
  if (account.role === "admin") menu.push({ key: "/accounts", icon: <TeamOutlined />, label: "帳號管理" });
  const selected = menu.find((m) => m.key !== "/" && loc.pathname.startsWith(m.key))?.key ?? "/";

  // 電腦側欄與窄螢幕抽屜共用同一份路由與角色清單。
  const navigation = <>
        <div className="brand">
          <div className="brand-mark" />
          SemNexus
        </div>
        <div style={{ padding: "0 20px 12px" }}>
          <div className="aurora-bar" />
        </div>
        <Menu mode="inline" selectedKeys={[selected]} items={menu} onClick={(e) => { nav(e.key); setMobileNav(false); }} />
  </>;
  return (
    <Layout style={{ minHeight: "100vh" }}>
      <Layout.Sider
        className="console-sider"
        width={224}
        theme="light"
        style={{ borderRight: "1px solid var(--border)" }}
      >
        {navigation}
      </Layout.Sider>
      <Drawer
        title="導覽"
        open={mobileNav}
        placement="left"
        width={245}
        onClose={() => setMobileNav(false)}
        styles={{ body: { padding: 0 } }}
      >
        {navigation}
      </Drawer>
      <Layout>
        <Layout.Header
          className="console-header"
          style={{
            display: "flex",
            justifyContent: "flex-end",
            alignItems: "center",
            gap: 12,
            padding: "0 24px",
          }}
        >
          <Button
            className="mobile-menu-button"
            aria-label="開啟導覽"
            icon={<MenuOutlined />}
            onClick={() => setMobileNav(true)}
          />
          <Button aria-label="API 文檔" icon={<FileTextOutlined />} href="/docs" target="_blank">
            <span className="console-docs-label">API 文檔</span>
          </Button>
          <Space className="account-identity">
            <span className="account-name">{account.display_name}</span>
            <Tag>{roles[account.role]}</Tag>
          </Space>
          <Button icon={<LogoutOutlined />} onClick={logout}>
            登出
          </Button>
        </Layout.Header>
        <Layout.Content>
          <Routes>
            <Route path="/" element={<DashboardPage writable={writable} />} />
            <Route path="/playground" element={<PlaygroundPage />} />
            <Route path="/terms" element={<TermsPage role={account.role} />} />
            <Route path="/models" element={<EntityModels writable={account.role !== "reader"} />} />
            <Route
              path="/releases"
              element={<Releases reviewer={account.role === "reviewer" || account.role === "admin"} />}
            />
            <Route path="/domains" element={<DomainsPage writable={writable} admin={account.role === "admin"} />} />
            <Route
              path="/datasources"
              element={<DataSourcesPage writable={writable} canConfigure={account.role === "admin"} />}
            />
            {account.role === "admin" && (
              <Route path="/accounts" element={<Accounts currentID={account.id} />} />
            )}
            <Route
              path="/import"
              element={
                <ImportPage
                  writable={account.role !== "reader"}
                  reviewer={account.role === "admin" || account.role === "reviewer"}
                />
              }
            />
            {writable && <Route path="/suggestions" element={<SuggestionsPage reviewer={reviewer} />} />}
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
