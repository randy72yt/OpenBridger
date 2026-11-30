// The matrix job compiles this file once against the tagged release and once against HEAD.
// Tables are accessed by name so that the seed binary does not require the new models.
package main

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"os"
	"path/filepath"
)

func check(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	if len(os.Args) != 4 {
		panic("expected engine, fresh/upgrade and seed/verify")
	}
	engine, dbCase, action := os.Args[1], os.Args[2], os.Args[3]
	if (dbCase != "fresh" && dbCase != "upgrade") || (action != "seed" && action != "verify") {
		panic("invalid migration scenario")
	}
	if action == "seed" && dbCase != "upgrade" {
		panic("seed applies only to the upgrade scenario")
	}
	base := "ob_pricing_" + dbCase
	dsn := func(name string) string {
		switch engine {
		case "sqlite":
			return "local"
		case "mysql":
			return fmt.Sprintf("root:%s@tcp(127.0.0.1:3306)/%s?charset=utf8mb4&parseTime=True", os.Getenv("MYSQL_PWD"), name)
		case "postgres":
			return fmt.Sprintf("postgres://postgres:%s@127.0.0.1:5432/%s?sslmode=disable", os.Getenv("PGPASSWORD"), name)
		default:
			panic("unsupported test database")
		}
	}
	dir := os.Getenv("PRICING_TEST_TMP")
	if engine == "sqlite" && dir == "" {
		panic("PRICING_TEST_TMP is required for SQLite")
	}
	common.IsMasterNode = true
	check(os.Setenv("SQL_DSN", dsn(base+"_main")))
	check(os.Setenv("LOG_SQL_DSN", dsn(base+"_log")))
	common.SQLitePath = filepath.Join(dir, base+"_main.db")
	check(model.InitDB())
	common.SQLitePath = filepath.Join(dir, base+"_log.db")
	check(model.InitLogDB())
	if action == "seed" {
		check(model.DB.Create(&model.ModelPriceProposal{PublicModel: "upgrade-test", Status: "approved", ProposedInputPrice: 1.23}).Error)
		check(model.LOG_DB.Create(&model.Log{ModelName: "upgrade-test", RequestId: "migration-fixture", Type: model.LogTypeConsume, Quota: 38}).Error)
		return
	}
	for _, table := range []string{"supplier_catalogs", "supplier_scopes", "supplier_charges", "supplier_charge_settlements", "supplier_ledger_cursors"} {
		if !model.DB.Migrator().HasTable(table) {
			panic("missing table: " + table)
		}
	}
	if !model.DB.Migrator().HasColumn(&model.ModelPriceProposal{}, "CostBasisDigest") || !model.DB.Migrator().HasIndex("supplier_charges", "idx_supplier_charge") {
		panic("missing proposal column or invoice index")
	}
	if dbCase == "upgrade" {
		var proposal model.ModelPriceProposal
		check(model.DB.Where("public_model = ?", "upgrade-test").First(&proposal).Error)
		var row model.Log
		check(model.LOG_DB.Where("request_id = ?", "migration-fixture").First(&row).Error)
		if proposal.ProposedInputPrice != 1.23 || proposal.Status != "approved" || row.Quota != 38 {
			panic("migration changed existing financial records")
		}
	}
	var version string
	sql := "SELECT version()"
	if engine == "sqlite" {
		sql = "SELECT sqlite_version()"
	}
	check(model.DB.Raw(sql).Scan(&version).Error)
	fmt.Printf("Verified %s %s, %s with a separate log database\n", engine, version, dbCase)
}
