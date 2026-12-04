package main
import (
 "math"
 "path/filepath"
 "testing"
 "time"
)
var positionFile string
func eq(t *testing.T, got,want float64) {
 t.Helper()
 if math.Abs(got-want)>1e-9 {t.Fatalf("got %v; want %v",got,want)}
}
func TestRebalanceAndCarry(t *testing.T) {
 start:=time.Date(2026,12,3,11,15,0,0,time.UTC)
 q:=quota{Reset:start.Add(week),Length:week,Left:80}
 p,_:=q.planAt(pacePlan{},start.Add(24*time.Hour-time.Minute))
 eq(t,p.PerDay,100.0/7)
 d1,_:=q.allowance(start.Add(23*time.Hour))
 _,over:=d1.variance(80);eq(t,over,20-100.0/7)
 q.Left=78
 p,_=q.planAt(p,start.Add(24*time.Hour+time.Minute))
 eq(t,p.OpeningLeft,80);eq(t,p.PerDay,80.0/6);eq(t,p.Carry,0)
 q.Plan=&p
 d2,_:=q.allowance(start.Add(26*time.Hour));eq(t,d2.afterToday,80-80.0/6)
 u,o:=d2.variance(78);eq(t,u,0);eq(t,o,0)
 q.Left=74
 p,_=q.planAt(p,start.Add(48*time.Hour-time.Minute))
 p,_=q.planAt(p,start.Add(48*time.Hour+time.Minute))
 eq(t,p.PerDay,80.0/6);eq(t,p.Carry,74-(80-80.0/6))
 q.Plan=&p
 d3,_:=q.allowance(start.Add(50*time.Hour))
 u,o=d3.variance(74);eq(t,u,74-(80-80.0/6));eq(t,o,0)
 u,o=d3.variance(d3.beforeToday);eq(t,u,0);eq(t,o,0)
 u,o=d3.variance(d3.afterToday-1);eq(t,u,0);eq(t,o,1)
 positionFile=filepath.Join(t.TempDir(),"position.txt")
 plans["Codex/Weekly"]=p
 rememberPacePlans(quotas{"Codex/Weekly":q},start.Add(50*time.Hour))
 plans=map[string]pacePlan{}
 loadPacePlans()
 eq(t,plans["Codex/Weekly"].PerDay,80.0/6)
 q.Reset=q.Reset.Add(week);q.Left=100
 p,_=q.planAt(p,start.Add(week))
 eq(t,p.PerDay,100.0/7);eq(t,p.Carry,0)
}
