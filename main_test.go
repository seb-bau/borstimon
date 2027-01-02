package main

import (
	"context"
	"testing"
)

func TestAdminWithoutSensorMigration(t *testing.T) {
	d := newDeviceTest(t)
	ctx := context.Background()
	d.exec("ALTER TABLE snmp_sensors DROP COLUMN last_answer")
	const column = "pg_attribute WHERE attrelid='snmp_sensors'::regclass AND attname='last_answer' AND NOT attisdropped"
	if err := prepareDatabase(ctx, d.db, true); err != nil {
		t.Fatal(err)
	}
	d.count(column, 0)
	if err := prepareDatabase(ctx, d.db, false); err != nil {
		t.Fatal(err)
	}
	d.count(column, 1)
	d.exec("DROP TABLE sessions")
	if err := prepareDatabase(ctx, d.db, true); err != nil {
		t.Fatal(err)
	}
	d.count("sessions", 0)
}
