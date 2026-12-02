SET NAMES utf8mb4;

-- M5 的訂單明細用於演示訂單粒度、買家關聯及支付口徑。既有演示庫也可重複執行。
CREATE TABLE IF NOT EXISTS dw.dwd_order (
  order_id BIGINT PRIMARY KEY,
  buyer_id BIGINT NOT NULL,
  order_status VARCHAR(16) NOT NULL,
  pay_amt DECIMAL(18, 2) NOT NULL,
  pay_time DATETIME
) COMMENT = '订单明细';
-- 擴充資料另以訂單鍵連回原表，讓既有演示庫也能重跑。
CREATE TABLE IF NOT EXISTS dw.order_extension (
 order_id BIGINT PRIMARY KEY, region_id BIGINT, store_id BIGINT, product_id BIGINT,
 refund_days INT, cost_amt DECIMAL(18,2), refund_amt DECIMAL(18,2)
);
CREATE OR REPLACE VIEW dw.v_order_detail AS
 SELECT o.*, DATE(o.pay_time) AS pay_day,x.region_id,x.store_id,x.product_id,x.refund_days,x.cost_amt,x.refund_amt
 FROM dw.dwd_order o LEFT JOIN dw.order_extension x ON o.order_id=x.order_id;
CREATE TABLE IF NOT EXISTS dw.dim_region (id BIGINT PRIMARY KEY, province VARCHAR(48), city VARCHAR(48));
CREATE TABLE IF NOT EXISTS dw.dim_store (id BIGINT PRIMARY KEY, region_id BIGINT);
CREATE TABLE IF NOT EXISTS dw.dim_product (id BIGINT PRIMARY KEY, category VARCHAR(48));
CREATE TABLE IF NOT EXISTS dw.dim_date (day_key DATE PRIMARY KEY, year_no INT, month_key CHAR(7));
CREATE TABLE IF NOT EXISTS dw.inventory (id BIGINT PRIMARY KEY, stock_day DATE, qty INT);
INSERT IGNORE INTO dw.dwd_order VALUES (91001, 901, 'PAID', 100, '2026-01-01 12:00:00'), (91002, 901, 'DONE', 200, '2026-01-02 11:00:00');
INSERT IGNORE INTO dw.order_extension VALUES (91001,1,1,1,30,60,0),(91002,2,1,2,45,90,10);
INSERT IGNORE INTO dw.dim_customer VALUES (901,'VIP3','2024-01-01');
-- 只修復先前用 latin1 客戶端寫入的演示文字，保留另行編輯過的名稱。
INSERT INTO dw.dim_region VALUES (1,'江苏','苏州'),(2,'浙江','杭州') AS seed
ON DUPLICATE KEY UPDATE
 province=IF(BINARY dim_region.province=BINARY CONVERT(CONVERT(CAST(seed.province AS BINARY) USING latin1) USING utf8mb4),seed.province,dim_region.province),
 city=IF(BINARY dim_region.city=BINARY CONVERT(CONVERT(CAST(seed.city AS BINARY) USING latin1) USING utf8mb4),seed.city,dim_region.city);
INSERT IGNORE INTO dw.dim_store VALUES (1,2);
INSERT INTO dw.dim_product VALUES (1,'服饰'),(2,'食品') AS seed
ON DUPLICATE KEY UPDATE
 category=IF(BINARY dim_product.category=BINARY CONVERT(CONVERT(CAST(seed.category AS BINARY) USING latin1) USING utf8mb4),seed.category,dim_product.category);
INSERT IGNORE INTO dw.dim_date VALUES ('2026-01-01',2026,'2026-01'),('2026-01-02',2026,'2026-01');
INSERT IGNORE INTO dw.inventory VALUES (1,'2026-01-01',30),(2,'2026-01-02',25);
