package oauth

import (
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestDeviceGrantCodeCollision(t *testing.T) {
	for _, key := range []string{"oauth_device_authorizations_user_code_hash_key", "device_code_hash", "PRIMARY"} {
		err := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'x' for key '" + key + "'\n[10.0.0.1:2882] [timestamp] [query]"}
		if isUserCodeCollision(err) != (key == "oauth_device_authorizations_user_code_hash_key") {
			t.Errorf("wrong collision decision for %s", key)
		}
	}
}
