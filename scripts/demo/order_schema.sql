-- M5 的訂單明細用於演示訂單粒度、買家關聯及支付口徑。既有演示庫也可重複執行。
CREATE TABLE IF NOT EXISTS dw.dwd_order (
  order_id BIGINT PRIMARY KEY,
  buyer_id BIGINT NOT NULL,
  order_status VARCHAR(16) NOT NULL,
  pay_amt DECIMAL(18, 2) NOT NULL,
  pay_time DATETIME
) COMMENT = '订单明细';
