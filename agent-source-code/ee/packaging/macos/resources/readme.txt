What gets installed

  /usr/local/libexec/patchmon/patchmon-agent
      The agent itself, run by launchd as a system service (net.patchmon.agent).

  /usr/local/libexec/patchmon/mas
      The open-source mas App Store client (MIT licence, in mas-LICENSE beside it), which the agent uses to update App Store apps. PatchMon's changes to it are in mas-patchmon.patch beside it.

  /usr/local/libexec/patchmon/LICENSE and THIRD-PARTY-NOTICES
      The licence of the agent and those of the software in it. "patchmon-agent licences" prints them too.

  /Applications/PatchMon Agent.app
      A menu bar app that shows the agent's status and lets you enrol this Mac.

Configuration is stored in /etc/patchmon and is readable by root only. Logs are written to /Library/Logs/PatchMon.

Enrolment

If your organisation manages this Mac, the agent enrols itself automatically from the settings your administrator has deployed. Otherwise, open PatchMon Agent from the menu bar after installation and paste the enrolment code from your PatchMon server.

Requirements

macOS 13 Ventura or later, on Apple silicon or Intel.
