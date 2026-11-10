package commands

func installWarningText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error() + "; anyone who can change that path can replace the agent, which runs as root. Fix its ownership and permissions or reinstall the agent."
}
