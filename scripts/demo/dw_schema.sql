-- 演示用「物理數倉」：在平台庫中建兩個 schema，模擬被接入的業務數據庫。
-- 由 scripts/seed_demo.py 執行（冪等）。
CREATE SCHEMA IF NOT EXISTS dw;
CREATE SCHEMA IF NOT EXISTS crm;

CREATE TABLE IF NOT EXISTS dw.dws_trade_d (
  dt            DATE        NOT NULL,
  shop_id       BIGINT      NOT NULL,
  customer_id   BIGINT,
  order_status  VARCHAR(16),
  gmv_amt       NUMERIC(18, 2),
  pay_amt       NUMERIC(18, 2),
  refund_amt    NUMERIC(18, 2),
  cost_amt      NUMERIC(18, 2),
  new_user_cnt  INT,
  PRIMARY KEY (dt, shop_id)
);
COMMENT ON TABLE  dw.dws_trade_d IS '交易日汇总';
COMMENT ON COLUMN dw.dws_trade_d.dt IS '日期分区';
COMMENT ON COLUMN dw.dws_trade_d.order_status IS '订单状态：PAID / CANCEL / REFUND';
COMMENT ON COLUMN dw.dws_trade_d.gmv_amt IS '下单金额';
COMMENT ON COLUMN dw.dws_trade_d.pay_amt IS '实付金额';
COMMENT ON COLUMN dw.dws_trade_d.refund_amt IS '退款金额';
COMMENT ON COLUMN dw.dws_trade_d.cost_amt IS '商品成本';
COMMENT ON COLUMN dw.dws_trade_d.new_user_cnt IS '新注册用户数';

CREATE TABLE IF NOT EXISTS dw.dim_customer (
  customer_id     BIGINT PRIMARY KEY,
  customer_level  VARCHAR(8),
  register_dt     DATE
);
COMMENT ON TABLE  dw.dim_customer IS '客户维表';
COMMENT ON COLUMN dw.dim_customer.customer_level IS '会员等级 VIP1~VIP4';

CREATE TABLE IF NOT EXISTS crm.account (
  account_id           BIGINT PRIMARY KEY,
  account_name         VARCHAR(128),
  account_tier         VARCHAR(8),
  annual_contract_amt  NUMERIC(18, 2)
);
COMMENT ON TABLE  crm.account IS 'B2B 企业客户';
COMMENT ON COLUMN crm.account.account_tier IS '客户分级：KA / SMB';
