package jobs

type Status int64

const (
	Running Status = iota + 1
	Stopped
	Finished
	Canceled
)

func (s Status) Int64() int64 {
	return int64(s)
}

type Action string

const (
	Toggle             Action = "toggle"
	ToggleBucket       Action = "toggle_bucket"
	EnableAll          Action = "enable_all"
	DisableAll         Action = "disable_all"
	EnableScheduled    Action = "enable_scheduled"
	EnableNonScheduled Action = "enable_non_scheduled"
)
