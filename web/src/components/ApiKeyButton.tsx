import { KeyOutlined } from "@ant-design/icons";
import { Button, Form, Input, Modal, Typography, message } from "antd";
import { useEffect, useState } from "react";
import { getApiKey, setApiKey } from "../api/client";

/**
 * 右上角的 API Key 設置按鈕。
 * 未設置 Key 時自動彈出；Key 只保存在本瀏覽器 localStorage，不會寫進前端代碼或發往其他地址。
 */
export function ApiKeyButton() {
  const [open, setOpen] = useState(false);
  const [key, setKey] = useState(getApiKey());

  useEffect(() => {
    if (!getApiKey()) setOpen(true);
  }, []);

  /** 保存並通知各頁面重新加載數據。 */
  const save = () => {
    setApiKey(key);
    setOpen(false);
    message.success("API Key 已保存");
  };

  return (
    <>
      <Button icon={<KeyOutlined />} onClick={() => setOpen(true)}>
        {getApiKey() ? "API Key 已設置" : "設置 API Key"}
      </Button>
      <Modal title="設置 API Key" open={open} onOk={save} onCancel={() => setOpen(false)} okText="保存">
        <Form layout="vertical">
          <Form.Item label="API Key" extra="管理操作需要 writer / reviewer / admin 權限的 Key。">
            <Input.Password value={key} onChange={(e) => setKey(e.target.value)} onPressEnter={save} autoFocus />
          </Form.Item>
        </Form>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0, fontSize: 12 }}>
          本地開發環境的 Key 定義在 deploy/docker-compose.yml 的 SEMNEXUS_API_KEYS 中。
        </Typography.Paragraph>
      </Modal>
    </>
  );
}
