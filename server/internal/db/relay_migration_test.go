package db

import "testing"

func TestRelayMigrationOrder(t *testing.T) {
	d := openAt(t, "0034_push.sql")
	if err := migrate(d, "0036_owner_relays.sql"); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name='0036_owner_relays.sql'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='owner_relays' AND type='table'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='revoke_owner_relays'") != 0 {
		t.Fatal("0036 must create only the relay queue")
	}
	if err := migrate(d, "0037_revoke_owner_relays.sql"); err != nil {
		t.Fatal(err)
	}
	if count(t, d, "SELECT count(*) FROM schema_migrations WHERE name='0037_revoke_owner_relays.sql'") != 1 ||
		count(t, d, "SELECT count(*) FROM sqlite_schema WHERE name='revoke_owner_relays' AND type='trigger'") != 1 {
		t.Fatal("0037 must install the revocation trigger")
	}
}
