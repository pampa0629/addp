package main

import (
	"errors"
	"regexp"

	"gorm.io/gorm"
)

const sqlPoolLocalRun = "ADDP_SQL_POOL_LOCAL_RUN_ID"
const localFixtureDatabase = "addp_test"

var sqlPoolRunPattern = regexp.MustCompile(`^addp-sql-pool-local-[0-9a-f]{32}$`)

func validateSQLPoolLocalEnvironment(values map[string]string, suite, output string) error {
	if suite != "sql-pool-consumer-flow" || !sqlPoolRunPattern.MatchString(values[sqlPoolLocalRun]) ||
		values["POSTGRES_DB"] != localFixtureDatabase || values["POSTGRES_HOST"] != "127.0.0.1" {
		return errors.New("local SQL pool requires its dedicated loopback database and run ID")
	}
	for _, key := range []string{"GITHUB_ACTIONS", "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED", "ADDP_ONLINE_LOCAL_SGM", "ADDP_EXECUTION_TRACE_LOCAL", "ADDP_CATALOG_BROWSER_LOCAL"} {
		if values[key] != "" {
			return errors.New("local SQL pool refuses other fixture profiles")
		}
	}
	return validateExecutionTraceOutput(output)
}

func requireLocalFixtureDatabase(db *gorm.DB, run string) error {
	var local bool
	if err := db.Raw("SELECT current_database() = ? AND current_setting('cluster_name') = ?", localFixtureDatabase, run).Scan(&local).Error; err != nil || !local {
		return errors.New("local fixture refuses a shared or foreign PostgreSQL cluster")
	}
	return nil
}

const damengLocalRun = "ADDP_DAMENG_LOCAL_RUN_ID"
const damengLocalSuite = "dameng-source-grants-local"

var damengLocalRunPattern = regexp.MustCompile(`^addp-dameng-local-[0-9a-f]{32}$`)

func validateDamengLocalEnvironment(values map[string]string, suite, output string) error {
	if suite != damengLocalSuite || !damengLocalRunPattern.MatchString(values[damengLocalRun]) ||
		values["POSTGRES_DB"] != localFixtureDatabase || values["POSTGRES_HOST"] != "127.0.0.1" {
		return errors.New("local DM8 requires its dedicated loopback database and run ID")
	}
	for _, key := range []string{"GITHUB_ACTIONS", "ADDP_ONLINE_HOST", "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED",
		"ADDP_ONLINE_LOCAL_SGM", "ADDP_EXECUTION_TRACE_LOCAL", "ADDP_CATALOG_BROWSER_LOCAL", sqlPoolLocalRun} {
		if values[key] != "" {
			return errors.New("local DM8 refuses other fixture profiles")
		}
	}
	return validateExecutionTraceOutput(output)
}
