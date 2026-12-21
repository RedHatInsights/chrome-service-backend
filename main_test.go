package main

import (
	"os"
	"testing"

	"github.com/RedHatInsights/chrome-service-backend/config"
	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
)

func TestMain(m *testing.M) {
	os.Exit(runTestsWithSQLite(m))
}

func runTestsWithSQLite(m *testing.M) int {
	file, err := os.CreateTemp("", "chrome-service-main-test-*.db")
	if err != nil {
		panic(err)
	}
	defer os.Remove(file.Name())
	if err := file.Close(); err != nil {
		panic(err)
	}
	cfg := config.Get()
	cfg.Test, cfg.DbName = true, file.Name()
	cfg.DashboardConfig.TemplatesWD = "."
	if err := database.Init(); err != nil {
		panic(err)
	}
	db, err := database.DB.DB()
	if err != nil {
		panic(err)
	}
	defer db.Close()
	util.InitUserIdentitiesCache()
	return m.Run()
}
