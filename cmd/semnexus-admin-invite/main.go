// Command semnexus-admin-invite 在有資料庫權限的主機上簽發首名管理員的設定密碼連結。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/cjw331819353-ux/SemNexus/internal/config"
	"github.com/cjw331819353-ux/SemNexus/internal/identity"
	"github.com/cjw331819353-ux/SemNexus/internal/store"
)

// main 只在交易提交後將啟用網址印至操作員終端，服務與代理的日誌皆不會收到片段中的憑據。
func main() {
	recoverAdmin := flag.Bool("recover", false, "為已啟用的本地 admin 換發密碼連結")
	flag.Parse()
	c, err := config.LoadConsole()
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := store.Open(ctx, config.Load().DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	var token string
	err = store.InTx(ctx, pool, func(tx pgx.Tx) error {
		var err error
		if *recoverAdmin {
			token, err = identity.RecoverAdmin(ctx, tx)
		} else {
			token, err = identity.Bootstrap(ctx, tx)
		}
		return err
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Origin + "/activate#" + token)
}
