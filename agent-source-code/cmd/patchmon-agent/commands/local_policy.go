package commands

import (
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
)

// localPolicyCheck enforces policy.yaml on compliance work an agent without the helper does itself.
func localPolicyCheck(req *privileged.Request) error {
	pol, _ := loadHostPolicy()
	if err := pol.CheckLocal(req); err != nil {
		logger.WithField("op", req.Op).Warn(logutil.Sanitize(err.Error()))
		return err
	}
	return nil
}
