package config

import "os"

func expandHealthCheck(hc *HealthCheck) {
	hc.Authorization = os.ExpandEnv(hc.Authorization)
	expandURL(&hc.Start)
	expandURL(&hc.End)
	expandURL(&hc.Failure)
}

func expandURL(u *Url) {
	u.Url = os.ExpandEnv(u.Url)
	u.Body = os.ExpandEnv(u.Body)
	for key, value := range u.Params {
		if text, ok := value.(string); ok {
			u.Params[key] = os.ExpandEnv(text)
		}
	}
}
