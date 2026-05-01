package reflect

import (
	"testing"
	"time"
)

func TestMatchCron_Wildcard(t *testing.T) {
	// * * * * * should match any time
	tm := time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC)
	ok, err := matchCron("* * * * *", tm)
	if err != nil {
		t.Fatalf("matchCron() error = %v", err)
	}
	if !ok {
		t.Error("wildcard cron should match any time")
	}
}

func TestMatchCron_SpecificValues(t *testing.T) {
	tests := []struct {
		name string
		expr string
		tm   time.Time
		want bool
	}{
		{
			name: "exact match",
			expr: "30 14 15 6 6",
			tm:   time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "minute mismatch",
			expr: "31 14 15 6 6",
			tm:   time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "hour mismatch",
			expr: "30 15 15 6 6",
			tm:   time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "match at midnight",
			expr: "0 0 * * *",
			tm:   time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "every 5 minutes at minute 0",
			expr: "*/5 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "every 5 minutes at minute 5",
			expr: "*/5 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 5, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "every 5 minutes at minute 3",
			expr: "*/5 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 3, 0, 0, time.UTC),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := matchCron(tt.expr, tt.tm)
			if err != nil {
				t.Fatalf("matchCron() error = %v", err)
			}
			if ok != tt.want {
				t.Errorf("matchCron(%q, %v) = %v, want %v", tt.expr, tt.tm, ok, tt.want)
			}
		})
	}
}

func TestMatchCron_Ranges(t *testing.T) {
	tests := []struct {
		name string
		expr string
		tm   time.Time
		want bool
	}{
		{
			name: "hour in range",
			expr: "0 9-17 * * 1-5",
			tm:   time.Date(2024, 6, 10, 12, 0, 0, 0, time.UTC), // Mon = 1
			want: true,
		},
		{
			name: "hour outside range",
			expr: "0 9-17 * * 1-5",
			tm:   time.Date(2024, 6, 10, 8, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "weekday in range",
			expr: "0 12 * * 1-5",
			tm:   time.Date(2024, 6, 12, 12, 0, 0, 0, time.UTC), // Wed = 3
			want: true,
		},
		{
			name: "weekday outside range (Sunday)",
			expr: "0 12 * * 1-5",
			tm:   time.Date(2024, 6, 16, 12, 0, 0, 0, time.UTC), // Sun = 0
			want: false,
		},
		{
			name: "minute range boundary",
			expr: "0-5 * * * *",
			tm:   time.Date(2024, 1, 1, 0, 5, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "minute range outside",
			expr: "0-5 * * * *",
			tm:   time.Date(2024, 1, 1, 0, 6, 0, 0, time.UTC),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := matchCron(tt.expr, tt.tm)
			if err != nil {
				t.Fatalf("matchCron() error = %v", err)
			}
			if ok != tt.want {
				t.Errorf("matchCron(%q, %v) = %v, want %v", tt.expr, tt.tm, ok, tt.want)
			}
		})
	}
}

func TestMatchCron_Steps(t *testing.T) {
	tests := []struct {
		name string
		expr string
		tm   time.Time
		want bool
	}{
		{
			name: "*/10 at minute 20",
			expr: "*/10 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 20, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "*/10 at minute 15",
			expr: "*/10 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 15, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "*/15 at minute 0",
			expr: "*/15 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "*/15 at minute 45",
			expr: "*/15 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 45, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "*/15 at minute 10",
			expr: "*/15 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 10, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "range with step: 10-30/10 at minute 20",
			expr: "10-30/10 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 20, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "range with step: 10-30/10 at minute 0",
			expr: "10-30/10 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "range with step: 10-30/10 at minute 40",
			expr: "10-30/10 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 40, 0, 0, time.UTC),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := matchCron(tt.expr, tt.tm)
			if err != nil {
				t.Fatalf("matchCron() error = %v", err)
			}
			if ok != tt.want {
				t.Errorf("matchCron(%q, %v) = %v, want %v", tt.expr, tt.tm, ok, tt.want)
			}
		})
	}
}

func TestMatchCron_Lists(t *testing.T) {
	tests := []struct {
		name string
		expr string
		tm   time.Time
		want bool
	}{
		{
			name: "list matches minute 1",
			expr: "1,15,30 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 1, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "list matches minute 15",
			expr: "1,15,30 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 15, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "list no match",
			expr: "1,15,30 * * * *",
			tm:   time.Date(2024, 1, 1, 12, 10, 0, 0, time.UTC),
			want: false,
		},
		{
			name: "hour list",
			expr: "0 8,12,18 * * *",
			tm:   time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			want: true,
		},
		{
			name: "weekday list",
			expr: "0 0 * * 1,3,5",
			tm:   time.Date(2024, 6, 10, 0, 0, 0, 0, time.UTC), // Mon = 1
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := matchCron(tt.expr, tt.tm)
			if err != nil {
				t.Fatalf("matchCron() error = %v", err)
			}
			if ok != tt.want {
				t.Errorf("matchCron(%q, %v) = %v, want %v", tt.expr, tt.tm, ok, tt.want)
			}
		})
	}
}

func TestMatchCron_InvalidExpression(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		wantErr bool
	}{
		{"too few fields", "* * *", true},
		{"too many fields", "* * * * * *", true},
		{"invalid step", "abc/0 * * * *", true},
		{"invalid range", "1-abc * * * *", true},
		{"zero step", "*/0 * * * *", true},
		{"empty string", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tm := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
			_, err := matchCron(tt.expr, tm)
			if (err != nil) != tt.wantErr {
				t.Errorf("matchCron(%q) error = %v, wantErr %v", tt.expr, err, tt.wantErr)
			}
		})
	}
}
