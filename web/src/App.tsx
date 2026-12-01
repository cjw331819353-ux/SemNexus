import {
  ApartmentOutlined,
  ApiOutlined,
  AuditOutlined,
  BookOutlined,
  DashboardOutlined,
  ExperimentOutlined,
  FileTextOutlined,
  ImportOutlined,
} from "@ant-design/icons";
import { Button, Layout, Menu } from "antd";
import { Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { ApiKeyButton } from "./components/ApiKeyButton";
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

/**
 * 應用外殼：左側導航 + 頂部工具條 + 路由內容區。
 * 頂部右側提供 API 文檔入口與 API Key 設置。
 */
export default function App() {
  const nav = useNavigate();
  const loc = useLocation();
  const selected = MENU.find((m) => m.key !== "/" && loc.pathname.startsWith(m.key))?.key ?? "/";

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
        <Menu mode="inline" selectedKeys={[selected]} items={MENU} onClick={(e) => nav(e.key)} />
      </Layout.Sider>
      <Layout>
        <Layout.Header
          style={{ display: "flex", justifyContent: "flex-end", alignItems: "center", gap: 12, padding: "0 24px" }}
        >
          <Button icon={<FileTextOutlined />} href="/docs" target="_blank">
            API 文檔
          </Button>
          <ApiKeyButton />
        </Layout.Header>
        <Layout.Content>
          <Routes>
            <Route path="/" element={<DashboardPage />} />
            <Route path="/playground" element={<PlaygroundPage />} />
            <Route path="/terms" element={<TermsPage />} />
            <Route path="/domains" element={<DomainsPage />} />
            <Route path="/datasources" element={<DataSourcesPage />} />
            <Route path="/import" element={<ImportPage />} />
            <Route path="/suggestions" element={<SuggestionsPage />} />
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
