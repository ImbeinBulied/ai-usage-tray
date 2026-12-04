package main

import ("testing"; "time")

func TestDeepSeekAdvanceWarning(t *testing.T) {
 for _,c:=range []struct{hour int; current,next string}{
  {0,"Off-peak","Peak"}, {3,"Peak","Off-peak"}, {5,"Off-peak","Peak"}, {9,"Peak","Off-peak"},
 } {
  transition:=time.Date(2026,12,3,c.hour+1,0,0,0,time.UTC)
  now:=transition.Add(-10*time.Minute)
  current,next,at:=deep(now)
  if current!=c.current||next!=c.next||!at.Equal(transition)||!deepWarning(now,at)||deepCountdown(now,at)!="10m" {
    t.Fatalf("%v: got %s, %s at %v",now,current,next,at)
  }
  if deepWarning(now.Add(-time.Second),at)||deepWarning(transition,at) {t.Fatal("warning window exceeded")}
 }
 weekend:=time.Date(2026,12,5,0,50,0,0,time.UTC)
 current,_,at:=deep(weekend)
 if current!="Off-peak"||deepWarning(weekend,at){t.Fatal("unexpected weekend warning")}
}
