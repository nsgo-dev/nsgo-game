package antiaddiction_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
)

func ExampleWindow() {
	loc := antiaddiction.BeijingLocation()
	holidays := map[string]bool{"2026-11-26": true}
	for _, now := range []time.Time{
		time.Date(2026, 11, 27, 19, 0, 0, 0, loc),  // Friday, before the window
		time.Date(2026, 11, 27, 20, 30, 0, 0, loc), // Friday, inside the window
		time.Date(2026, 11, 26, 20, 30, 0, 0, loc), // Thursday, a holiday
		time.Date(2026, 11, 30, 20, 30, 0, 0, loc), // Monday
	} {
		ok, until := antiaddiction.Window(15, now, holidays)
		fmt.Println(now.Format("Mon 15:04"), ok, until.Format("2006-01-02 15:04"))
	}
	// Adults have no window.
	ok, until := antiaddiction.Window(30, time.Date(2026, 11, 30, 9, 0, 0, 0, loc), nil)
	fmt.Println("adult:", ok, until.IsZero())
	// Output:
	// Fri 19:00 false 2026-11-27 20:00
	// Fri 20:30 true 2026-11-27 21:00
	// Thu 20:30 true 2026-11-26 21:00
	// Mon 20:30 false 2026-12-01 00:00
	// adult: true true
}

func ExampleCalendar() {
	cal, err := antiaddiction.ParseCalendar([]byte("version: 1\nholidays:\n  - \"2026-10-01\"\nworkdays:\n  - \"2026-10-10\"\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	loc := antiaddiction.BeijingLocation()
	for _, now := range []time.Time{
		time.Date(2026, 10, 1, 20, 30, 0, 0, loc),  // Thursday holiday
		time.Date(2026, 10, 10, 20, 30, 0, 0, loc), // Saturday make-up workday
	} {
		ok, _ := cal.Allowed(14, now)
		fmt.Println(now.Format("2006-01-02"), ok)
	}
	// Output:
	// 2026-10-01 true
	// 2026-10-10 false
}

func ExampleSpendAllowed() {
	fmt.Println(antiaddiction.Band(12) == antiaddiction.Age8To15)
	perPayment, perMonth := antiaddiction.SpendLimit(12)
	fmt.Println("limits:", perPayment, perMonth)

	fmt.Println(antiaddiction.SpendAllowed(12, 50, 100)) // within both caps
	fmt.Println(antiaddiction.SpendAllowed(12, 60, 0))   // over the per-payment cap
	fmt.Println(antiaddiction.SpendAllowed(12, 50, 180)) // over the monthly cap
	fmt.Println(antiaddiction.SpendAllowed(7, 1, 0))     // under 8 may not pay
	fmt.Println(antiaddiction.SpendAllowed(30, 1000, 0)) // adults have no cap
	// Output:
	// true
	// limits: 50 200
	// true
	// false
	// false
	// false
	// true
}
