package main

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"
)

type testSeries struct {
	From, Now time.Time
	Step      int
	Points    []struct {
		At                                                                          time.Time
		Avg, Loss, Incoming, Outgoing, InErrors, OutErrors, InDiscards, OutDiscards *float64
		Min, Max, Count                                                             map[string]float64
	}
}

func (d deviceTest) series(path string, step, size int) testSeries {
	d.t.Helper()
	var result testSeries
	raw := d.call("GET", path, "", 200)
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		d.t.Fatal(err)
	}
	if result.Step != step || len(result.Points) != size || !result.From.Before(result.Now) {
		d.t.Fatalf("Zeitraum: %s: %s", path, raw)
	}
	for i, p := range result.Points {
		if p.At.Before(result.From) || p.At.After(result.Now) || (i > 0 && !p.At.After(result.Points[i-1].At)) {
			d.t.Fatalf("Zeitreihe: %s", raw)
		}
	}
	return result
}

func (d deviceTest) drain(store sampleStore, stage int, limit int) {
	d.t.Helper()
	for range 100 {
		n, err := store.compact(context.Background(), d.db, archiveStages[stage], limit)
		if err != nil {
			d.t.Fatal(err)
		}
		if n < limit {
			return
		}
	}
	d.t.Fatal("Archivierung endet nicht")
}

func TestArchive(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(schema)
	d.exec(`SET TIME ZONE 'Europe/Berlin';
 INSERT INTO devices(name,address,group_name) VALUES('A','localhost','Test'),('B','localhost','Test');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 INSERT INTO snmp_sensors(device_id,kind,label,target,interval_s) VALUES(1,'traffic','Port','1',60);
 INSERT INTO ping_samples(sensor_id,measured_at,min_ms,avg_ms,max_ms,loss,problem)
 SELECT 1,date_trunc('day',now(),'UTC')-age+offset_s*interval '1 second',lo,v,hi,loss,''
 FROM (VALUES
 (interval '8 days',0,1,6,9,0),(interval '8 days',30,2,12,24,0),
 (interval '8 days',120,NULL,NULL,NULL,100),(interval '8 days',300,50,60,90,0),
 (interval '40 days',0,1,3,7,0),(interval '40 days',30,1,6,9,0),
 (interval '40 days',480,1,30,50,0),
 (interval '2 years',0,1,6,18,0),(interval '2 years',40,1,12,21,0),
 (interval '2 years',7200,10,120,190,0),
 (interval '6 years',0,1,7,12,0)) AS m(age,offset_s,lo,v,hi,loss);
 INSERT INTO ping_samples(sensor_id,avg_ms,loss,problem) VALUES(1,4,0,'');
 INSERT INTO snmp_samples(sensor_id,measured_at,incoming,outgoing,in_errors,out_errors,in_discards,out_discards,problem)
 SELECT 1,date_trunc('day',now(),'UTC')-age+offset_s*interval '1 second',v,2*v,ie,3,4,5,''
 FROM (VALUES(interval '8 days',0,10,NULL),(interval '8 days',40,30,4),
 (interval '40 days',0,120,6),(interval '2 years',0,50,8),(interval '6 years',0,1,1)) AS m(age,offset_s,v,ie)`)
	check := func() {
		t.Helper()
		d.series("/1/history?hours=168", 1800, 1)
		month := d.series("/1/history?hours=720", 300, 3)
		first := month.Points[0]
		if *first.Avg != 9 || first.Min["avg"] != 1 || first.Max["avg"] != 24 || first.Count["avg"] != 2 || first.Count["loss"] != 3 || math.Abs(*first.Loss-100.0/3) > 1e-8 || first.Max["loss"] != 100 {
			t.Fatalf("Ping: %+v", first)
		}
		year := d.series("/1/history?hours=8760", 3600, 3)
		if *year.Points[0].Avg != 13 || *year.Points[1].Avg != 26 || year.Points[1].Max["avg"] != 90 {
			t.Fatal("Stundenwerte", year)
		}
		days := d.series("/1/history?hours=43800", 86400, 4)
		if *days.Points[0].Avg != 46 || days.Points[0].Max["avg"] != 190 || days.Points[0].Count["avg"] != 3 {
			t.Fatal("Tageswerte", days)
		}
		traffic := d.series("/1/history?hours=720&sensor=1", 300, 1).Points[0]
		if *traffic.Incoming != 20 || *traffic.Outgoing != 40 || traffic.Max["outgoing"] != 60 || traffic.Min["incoming"] != 10 ||
			traffic.Count["inErrors"] != 1 || *traffic.InErrors != 4 || *traffic.OutErrors != 3 || *traffic.InDiscards != 4 || *traffic.OutDiscards != 5 {
			t.Fatal("Traffic", traffic)
		}
		d.series("/1/history?hours=43800&sensor=1", 86400, 3)
		d.series("/2/history?hours=43800&sensor=1", 86400, 0)
	}
	check()
	for _, store := range []sampleStore{pingStore, sensorStore} {
		for i := range archiveStages {
			d.drain(store, i, 1)
		}
	}
	check()
	d.count("ping_samples", 1)
	d.count("snmp_samples", 0)
	d.count("ping_archive WHERE resolution=300", 4)
	d.count("ping_archive WHERE resolution=3600", 2)
	d.count("ping_archive WHERE resolution=86400", 2)
	d.count("snmp_archive WHERE resolution=86400", 6)
	d.exec(schema)
	for i := range archiveStages {
		d.drain(pingStore, i, 10)
	}
	check()
	d.call("GET", "/1/history?hours=123", "", 400)
	d.call("DELETE", "/1/ping", "", 204)
	d.count("ping_archive", 0)
	d.call("DELETE", "/1", "", 204)
	d.count("snmp_archive", 0)
}

func TestArchiveRollback(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('A','localhost','Test');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 INSERT INTO ping_samples(sensor_id,measured_at,avg_ms,loss,problem) VALUES(1,now()-interval '10 days',1,0,'');
 ALTER TABLE ping_archive ADD CONSTRAINT simulated_failure CHECK(false)`)
	if _, err := pingStore.compact(context.Background(), d.db, archiveStages[0], 100); err == nil {
		t.Fatal("Fehler erwartet")
	}
	d.count("ping_samples", 1)
	d.count("ping_archive", 0)
	d.exec("ALTER TABLE ping_archive DROP CONSTRAINT simulated_failure")
	d.drain(pingStore, 0, 100)
	d.count("ping_samples", 0)
	d.count("ping_archive", 2)
}

func TestHistoryGaps(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('A','localhost','Test');
 INSERT INTO snmp_sensors(device_id,kind,label,target,interval_s) VALUES(1,'ssh_cpu','CPU','all',60);
 INSERT INTO snmp_samples(sensor_id,measured_at,incoming,problem)
 VALUES(1,now()-interval '2 minutes',0,''),(1,now()-interval '1 minute',NULL,'Zeitüberschreitung'),(1,now(),70,'')`)
	points := d.series("/1/history?hours=1&sensor=1", 5, 3).Points
	if points[0].Incoming == nil || *points[0].Incoming != 0 || points[1].Incoming != nil || points[1].Count["incoming"] != 0 || *points[2].Incoming != 70 {
		t.Fatal("Nullwert und Messlücke müssen unterscheidbar bleiben", points)
	}
}
