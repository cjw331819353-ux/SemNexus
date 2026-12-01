-- 演示用「物理數倉」（MySQL 8.4）：兩個庫 dw、crm 模擬被接入的業務數據庫。
-- 由 docker-compose 的 warehouse 服務在首次初始化時執行（/docker-entrypoint-initdb.d）。
-- 平台只用只讀賬號 semnexus_ro 讀取 information_schema，不讀業務數據。
SET NAMES utf8mb4;

CREATE DATABASE IF NOT EXISTS dw  DEFAULT CHARACTER SET utf8mb4;
CREATE DATABASE IF NOT EXISTS crm DEFAULT CHARACTER SET utf8mb4;

CREATE TABLE IF NOT EXISTS dw.dws_trade_d (
  dt            DATE           NOT NULL COMMENT '日期分区',
  shop_id       BIGINT         NOT NULL,
  customer_id   BIGINT,
  order_status  VARCHAR(16)             COMMENT '订单状态：PAID / CANCEL / REFUND',
  gmv_amt       DECIMAL(18, 2)          COMMENT '下单金额',
  pay_amt       DECIMAL(18, 2)          COMMENT '实付金额',
  refund_amt    DECIMAL(18, 2)          COMMENT '退款金额',
  cost_amt      DECIMAL(18, 2)          COMMENT '商品成本',
  new_user_cnt  INT                     COMMENT '新注册用户数',
  PRIMARY KEY (dt, shop_id)
) COMMENT = '交易日汇总';

CREATE TABLE IF NOT EXISTS dw.dim_customer (
  customer_id     BIGINT PRIMARY KEY,
  customer_level  VARCHAR(8) COMMENT '会员等级 VIP1~VIP4',
  register_dt     DATE
) COMMENT = '客户维表';

CREATE TABLE IF NOT EXISTS crm.account (
  account_id           BIGINT PRIMARY KEY,
  account_name         VARCHAR(128),
  account_tier         VARCHAR(8)     COMMENT '客户分级：KA / SMB',
  annual_contract_amt  DECIMAL(18, 2)
) COMMENT = 'B2B 企业客户';

-- 只讀賬號：平台同步元數據只需要 SELECT（information_schema 按權限可見）。
CREATE USER IF NOT EXISTS 'semnexus_ro'@'%' IDENTIFIED BY 'semnexus_ro';
GRANT SELECT ON dw.*  TO 'semnexus_ro'@'%';
GRANT SELECT ON crm.* TO 'semnexus_ro'@'%';
