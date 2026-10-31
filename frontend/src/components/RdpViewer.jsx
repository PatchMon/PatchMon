/**
 * RdpViewer - In-browser RDP for Windows hosts via Apache Guacamole (guacd)
 *
 * Uses guacamole-common-js with WebSocket tunnel to the PatchMon server.
 * The backend bridges the agent RDP proxy to guacd (a local subprocess or a sidecar).
 *
 * Error UX: every failure maps to a stable code (server-supplied in the
 * ticket response, or client-derived from Guacamole status codes) and renders
 * a specific guidance block. Before connecting, a requirements checklist is
 * shown so the user knows what RDP needs end-to-end.
 */

import Guacamole from "guacamole-common-js";
import {
	AlertCircle,
	CheckCircle2,
	ChevronDown,
	ChevronRight,
	Info,
	Maximize2,
	Minimize2,
	Monitor,
	Power,
	RefreshCw,
	X,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { rdpAPI } from "../utils/api";
import {
	loadRdpKeyboardLayout,
	RDP_KEYBOARD_LAYOUTS,
	saveRdpKeyboardLayout,
} from "../utils/rdpKeyboardLayouts";

const browserLanguages = () =>
	navigator.languages?.length ? navigator.languages : [navigator.language];

// Guacamole Status codes we surface with bespoke guidance. See
// https://guacamole.apache.org/doc/gug/protocol-reference.html#status-codes
const GUAC_STATUS_CLIENT_UNAUTHORIZED = 0x0301; // 769
const GUAC_STATUS_CLIENT_FORBIDDEN = 0x0303; // 771
const GUAC_STATUS_RESOURCE_NOT_FOUND = 0x0204; // 516 — missing ticket/resource
const GUAC_STATUS_UPSTREAM_NOT_FOUND = 0x0207; // 519 — guacd could not open the upstream RDP session
const GUAC_STATUS_UPSTREAM_UNAVAILABLE = 0x0208; // 520 — upstream reached, session setup failed

const KEYSYM_V = 0x76;
const KEYSYM_V_UPPER = 0x56;
const KEYSYM_CTRL_L = 0xffe3;
const CTRL_KEYSYMS = [0xffe3, 0xffe4];
const COMMAND_KEYSYMS = [0xffe7, 0xffe8, 0xffeb, 0xffec];
const PASTE_FALLBACK_MS = 300;
const RESIZE_DEBOUNCE_MS = 400;
const MIN_REMOTE_DIMENSION = 200;

const evenFloor = (n) => Math.floor(n / 2) * 2;

const measureDisplaySize = (element) => ({
	width: evenFloor(element?.offsetWidth || 1024),
	height: evenFloor(element?.offsetHeight || 768),
});

const SECURITY_NEGOTIATION_PATTERNS = [
	"wrong security type",
	"security type",
	"security negotiation",
	"protocol security negotiation",
	"certificate",
	"tls",
	"ssl",
	"credssp",
	"self-signed",
];

const AUTH_FAILURE_PATTERNS = [
	"logon failure",
	"authentication failed",
	"authentication failure",
	"access denied",
	"account restriction",
	"invalid credentials",
	"login failed",
	"password expired",
	"not allowed to log in",
	"log in through remote desktop",
	"status_logon_failure",
	"status_account_restriction",
	"status_password_expired",
	"status_logon_type_not_granted",
];

/**
 * Guidance blocks rendered in the error panel. Keyed by code returned from the
 * backend (server classifies agent errors into these codes) plus client-side
 * codes derived from Guacamole status.
 */
const GUIDANCE = {
	guacd_unavailable: {
		title: "guacd is not running on the PatchMon server",
		body: [
			"The RDP gateway (guacd) is required to render Windows desktops in the browser.",
			"On the PatchMon server, install and start guacd:",
		],
		code: `# Debian / Ubuntu
apt install guacd

# RHEL / CentOS / Rocky (EPEL)
dnf install guacd

# Docker: run the guacamole/guacd sidecar with network_mode: "service:server"
# and set GUACD_ADDRESS=127.0.0.1:4822 (see the operator guide)`,
		doc: "See Internal documentation: technical/WINDOWS.md",
	},
	agent_disconnected: {
		title: "The PatchMon agent on this host is not connected",
		body: [
			"The agent must be running and maintain a WebSocket to the PatchMon server for RDP to work.",
			"Check the agent service status on the Windows host:",
		],
		code: `# PowerShell (as Administrator)
Get-Service -Name PatchMonAgent
Start-Service -Name PatchMonAgent

# Or inspect recent logs
Get-Content "C:\\ProgramData\\PatchMon\\patchmon-agent.log" -Tail 200`,
	},
	agent_timeout: {
		title: "The agent did not respond in time",
		body: [
			"The RDP proxy request was sent but no reply arrived within 12 seconds.",
			"Usually this means the agent is unhealthy or the network link is saturated. Try again, and if it keeps failing, restart the agent service.",
		],
	},
	agent_rdp_disabled: {
		title: "RDP proxy is disabled in the agent config",
		body: [
			"The agent rejected the request because the RDP proxy integration is not enabled. This must be enabled manually on the host; it cannot be pushed from the server.",
			"Edit the agent config and restart the service:",
		],
		code: `# C:\\ProgramData\\PatchMon\\config.yml
integrations:
    rdp-proxy-enabled: true

# Then restart the agent
Restart-Service -Name PatchMonAgent`,
	},
	rdp_port_unreachable: {
		title: "The Windows host's RDP service is not reachable on port 3389",
		body: [
			"The agent connected to the server but could not open a TCP connection to localhost:3389 on the host.",
			"PatchMon only needs the service listening locally on the host. You do not need to expose RDP publicly just to make browser RDP work.",
			"On the Windows host, confirm Remote Desktop is enabled and listening:",
		],
		code: `# PowerShell (as Administrator)
# 1. Enable Remote Desktop
Set-ItemProperty -Path 'HKLM:\\System\\CurrentControlSet\\Control\\Terminal Server' -Name fDenyTSConnections -Value 0

# 2. Confirm the service is running and listening locally
Get-Service TermService
Test-NetConnection -ComputerName localhost -Port 3389
Get-NetTCPConnection -LocalPort 3389 -State Listen`,
	},
	rdp_upstream_unreachable: {
		title: "guacd could not reach the RDP session",
		body: [
			"The RDP gateway (guacd) on the PatchMon server accepted the session, but the connection to the Windows desktop was refused or dropped before it started.",
		],
		causes: [
			"Remote Desktop is disabled on the Windows host.",
			"guacd cannot connect back to the PatchMon server's RDP session listener. Deploy guacd as in the shipped Docker Compose file, or on the same host as the PatchMon server.",
			"guacd or the PatchMon server restarted while the session was open. Retry the connection.",
		],
		code: `# PowerShell (as Administrator): enable Remote Desktop
Set-ItemProperty -Path 'HKLM:\\System\\CurrentControlSet\\Control\\Terminal Server' -Name fDenyTSConnections -Value 0`,
	},
	agent_invalid_host: {
		title: "The agent rejected the proxy host",
		body: [
			"The server requested a proxy target that the agent refused to dial. This is typically a version mismatch: update the PatchMon agent on the host to the latest release.",
		],
	},
	agent_error: {
		title: "The agent reported an error",
		body: [
			"The RDP proxy could not be established. The raw diagnostic text from the agent is shown above for troubleshooting.",
			"Treat that text as untrusted diagnostic output and verify it against the curated guidance in PatchMon before acting on it.",
		],
	},
	agent_send_failed: {
		title: "Could not deliver the RDP proxy request to the agent",
		body: [
			"The agent's WebSocket was accepted but the write failed. The agent may have just disconnected. Wait a few seconds and try again.",
		],
	},
	max_sessions: {
		title: "Too many concurrent RDP sessions",
		body: [
			"The server is at its concurrent RDP session limit. Close unused sessions and try again.",
		],
	},
	max_sessions_context: {
		title: "Too many concurrent RDP sessions for this PatchMon instance",
		body: [
			"This PatchMon instance is at its concurrent RDP session limit. Close unused sessions and try again.",
		],
	},
	rdp_session_ended: {
		title: "The RDP session ended before it started",
		body: ["Click Connect again."],
	},
	rdp_ticket_invalid: {
		title: "The RDP connection ticket is no longer valid",
		body: [
			"Tickets expire after a few minutes and can only be used once. Click Connect again to get a new one. If it keeps failing, check that your role still allows remote access.",
		],
	},
	invalid_keyboard_layout: {
		title: "The server does not support this keyboard layout",
		body: [
			"Pick another layout from the list and connect again. If the list offers a layout the server rejects, the frontend and server versions do not match.",
		],
	},
	rate_limited: {
		title: "Too many RDP connection attempts",
		body: ["Wait a minute, then click Connect again."],
	},
	server_error: {
		title: "An unexpected server error occurred",
		body: [
			"The request failed on the server. Check the PatchMon server logs for details.",
		],
	},
	rdp_auth_failed: {
		title: "Authentication to the Windows host failed",
		body: [
			"The Windows host accepted the connection but refused the credentials.",
			"Confirm the username and password are correct. If the host requires Network Level Authentication (NLA), the credentials must belong to a user permitted by the host's Remote Desktop settings.",
			"If you left credentials blank, try providing them explicitly, as some hosts do not allow NLA with empty credentials.",
		],
	},
	rdp_security_negotiation_failed: {
		title: "The Windows host rejected the RDP security negotiation",
		body: [
			"PatchMon reached the host, but Windows and guacd could not agree on the RDP security layer or certificate checks.",
			"Verify the host's RDP certificate is valid and that its Remote Desktop security policy is compatible with the mode PatchMon requested. If the host was recently hardened, compare the host policy with the PatchMon server logs before changing it.",
		],
	},
	rdp_gateway_failed: {
		title: "The Windows host refused the RDP session after TCP connected",
		body: [
			"PatchMon reached the host's RDP service through the agent, but Windows refused the session setup after the TCP connection opened.",
			"This can still be caused by credentials, NLA policy, Remote Desktop permissions, or an RDP security-layer mismatch. Try explicit credentials first, then verify the account is allowed to sign in via Remote Desktop and compare the host's RDP policy with the requested mode in the PatchMon server logs.",
		],
	},
	rdp_unknown: {
		title: "RDP connection failed",
		body: [
			"The connection failed for an unclassified reason. The underlying message is shown above.",
		],
	},
};

/**
 * Pick a guidance code from either an HTTP error response (ticket creation)
 * or a Guacamole Status object (tunnel/client onerror).
 */
export const deriveCodeFromHttpError = (err) => {
	const data = err?.response?.data;
	if (data?.code && GUIDANCE[data.code]) return data.code;
	if (err?.response?.status === 429) return "rate_limited";
	const msg = (data?.error || err?.message || "").toLowerCase();
	if (msg.includes("guacd")) return "guacd_unavailable";
	if (
		msg.includes("agent not connected") ||
		msg.includes("agent is not connected")
	)
		return "agent_disconnected";
	if (msg.includes("rdp-proxy-enabled")) return "agent_rdp_disabled";
	return "rdp_unknown";
};

export const classifyGuacUpstreamFailure = (message) => {
	const lower = (message || "").toLowerCase();
	if (
		SECURITY_NEGOTIATION_PATTERNS.some((pattern) => lower.includes(pattern))
	) {
		return "rdp_security_negotiation_failed";
	}
	if (AUTH_FAILURE_PATTERNS.some((pattern) => lower.includes(pattern))) {
		return "rdp_auth_failed";
	}
	return "rdp_gateway_failed";
};

export const parseCodedMessage = (message) => {
	const match = /^([a-z_]+): (.*)$/s.exec(message || "");
	if (match && GUIDANCE[match[1]]) return { code: match[1], text: match[2] };
	return { code: null, text: message };
};

export const guacErrorFromStatus = (status, fallback) => {
	const { code, text } = parseCodedMessage(status?.message);
	return {
		code: code || deriveCodeFromGuacStatus(status),
		message: text || fallback,
	};
};

export const deriveCodeFromGuacStatus = (status) => {
	const code = status?.code;
	switch (code) {
		case GUAC_STATUS_CLIENT_UNAUTHORIZED:
		case GUAC_STATUS_CLIENT_FORBIDDEN:
			return "rdp_auth_failed";
		case GUAC_STATUS_RESOURCE_NOT_FOUND:
			return "rdp_unknown";
		case GUAC_STATUS_UPSTREAM_NOT_FOUND:
			return "rdp_upstream_unreachable";
		case GUAC_STATUS_UPSTREAM_UNAVAILABLE:
			return classifyGuacUpstreamFailure(status?.message);
		default:
			return "rdp_unknown";
	}
};

const Requirement = ({ children }) => (
	<li className="flex items-start gap-2 text-sm text-secondary-300">
		<CheckCircle2 className="h-4 w-4 text-primary-500 shrink-0 mt-0.5" />
		<span>{children}</span>
	</li>
);

const ErrorPanel = ({ code, message, onRetry }) => {
	const guidance = GUIDANCE[code] || GUIDANCE.rdp_unknown;
	return (
		<div className="w-full max-w-2xl bg-secondary-800 border border-secondary-700 rounded-lg p-5 shadow-lg">
			<div className="flex items-start gap-3">
				<AlertCircle className="h-6 w-6 text-danger-400 shrink-0 mt-0.5" />
				<div className="flex-1 min-w-0">
					<h3 className="text-base font-semibold text-white">
						{guidance.title}
					</h3>
					{message && (
						<pre className="mt-2 whitespace-pre-wrap text-xs text-danger-300 bg-secondary-900/60 border border-secondary-700 rounded p-2 font-mono">
							{message}
						</pre>
					)}
					<div className="mt-3 space-y-2">
						{guidance.body.map((p) => (
							<p key={p} className="text-sm text-secondary-300">
								{p}
							</p>
						))}
					</div>
					{guidance.causes && (
						<ul className="mt-2 list-disc pl-5 space-y-1 text-sm text-secondary-300">
							{guidance.causes.map((c) => (
								<li key={c}>{c}</li>
							))}
						</ul>
					)}
					{guidance.code && (
						<pre className="mt-3 text-xs text-secondary-200 bg-black/40 border border-secondary-700 rounded p-3 font-mono overflow-x-auto">
							{guidance.code}
						</pre>
					)}
					{guidance.doc && (
						<p className="mt-2 text-xs text-secondary-500">{guidance.doc}</p>
					)}
					{onRetry && (
						<button
							type="button"
							onClick={onRetry}
							className="mt-4 inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md bg-primary-600 hover:bg-primary-500 text-white text-sm font-medium"
						>
							<RefreshCw className="h-4 w-4" />
							Retry
						</button>
					)}
				</div>
			</div>
		</div>
	);
};

const RequirementsChecklist = ({ open, onToggle }) => (
	<div className="w-full max-w-2xl bg-secondary-800/60 border border-secondary-700 rounded-lg">
		<button
			type="button"
			onClick={onToggle}
			className="w-full flex items-center gap-2 px-4 py-3 text-left"
			aria-expanded={open}
		>
			{open ? (
				<ChevronDown className="h-4 w-4 text-secondary-400" />
			) : (
				<ChevronRight className="h-4 w-4 text-secondary-400" />
			)}
			<Info className="h-4 w-4 text-primary-500" />
			<span className="text-sm font-medium text-white">
				What does RDP need to work?
			</span>
		</button>
		{open && (
			<div className="px-4 pb-4 space-y-3">
				<p className="text-xs text-secondary-400">
					In-browser RDP bridges your browser → PatchMon server (guacd) →
					PatchMon agent on the host → Windows RDP service on port 3389. All
					four pieces must be in place.
				</p>
				<ul className="space-y-2">
					<Requirement>
						<strong className="text-white">On the Windows host:</strong> Remote
						Desktop enabled and listening on <code>3389</code>.
					</Requirement>
					<Requirement>
						<strong className="text-white">PatchMon agent</strong> installed,
						connected, and at a recent version.
					</Requirement>
					<Requirement>
						<strong className="text-white">Agent config:</strong>{" "}
						<code>integrations: rdp-proxy-enabled: true</code> in{" "}
						<code>config.yml</code>, then restart the agent service. This is
						opt-in per host; the server cannot enable it remotely.
					</Requirement>
					<Requirement>
						<strong className="text-white">PatchMon server:</strong>{" "}
						<code>guacd</code> running locally or as a sidecar, with{" "}
						<code>GUACD_ADDRESS</code> pointing to it.
					</Requirement>
				</ul>
				<p className="text-xs text-secondary-500">
					Valid credentials for a user with Remote Desktop access are usually
					required. If blank credentials fail, retry with an explicit username
					and password.
				</p>
			</div>
		)}
	</div>
);

const RdpViewer = ({ host, isOpen }) => {
	const displayRef = useRef(null);
	const clientRef = useRef(null);
	const tunnelRef = useRef(null);
	const mouseRef = useRef(null);
	const keyboardRef = useRef(null);
	const resizeObserverRef = useRef(null);
	const teardownInputRef = useRef(null);
	const resizeTimerRef = useRef(null);
	const sentSizeRef = useRef(null);

	const [isConnecting, setIsConnecting] = useState(false);
	const [isConnected, setIsConnected] = useState(false);
	const [error, setError] = useState(null); // { code, message } | null
	const [isFullscreen, setIsFullscreen] = useState(false);
	const [requirementsOpen, setRequirementsOpen] = useState(false);
	const [remoteClipboard, setRemoteClipboard] = useState(null);
	const [keyboardLayout, setKeyboardLayout] = useState(() =>
		loadRdpKeyboardLayout(host?.id, browserLanguages()),
	);
	const [credentials, setCredentials] = useState({
		username: "",
		password: "",
	});

	const clearCredentials = useCallback(() => {
		setCredentials({
			username: "",
			password: "",
		});
	}, []);

	/** Scale the Guacamole display to fit the container */
	const scaleDisplay = useCallback(() => {
		const client = clientRef.current;
		const container = displayRef.current;
		if (!client || !container) return;

		const display = client.getDisplay();
		const displayWidth = display.getWidth();
		const displayHeight = display.getHeight();
		if (!displayWidth || !displayHeight) return;

		const containerWidth = container.offsetWidth;
		const containerHeight = container.offsetHeight;
		const scale = Math.min(
			containerWidth / displayWidth,
			containerHeight / displayHeight,
		);

		display.scale(scale);
	}, []);

	const disconnect = useCallback(
		(options = {}) => {
			window.clearTimeout(resizeTimerRef.current);
			sentSizeRef.current = null;
			setRemoteClipboard(null);
			teardownInputRef.current?.();
			teardownInputRef.current = null;
			if (resizeObserverRef.current) {
				resizeObserverRef.current.disconnect();
				resizeObserverRef.current = null;
			}
			if (clientRef.current) {
				try {
					clientRef.current.disconnect();
				} catch {
					// ignore
				}
				clientRef.current = null;
			}
			if (tunnelRef.current) {
				try {
					tunnelRef.current.disconnect();
				} catch {
					// ignore
				}
				tunnelRef.current = null;
			}
			if (mouseRef.current) {
				mouseRef.current = null;
			}
			keyboardRef.current = null;
			if (options.clearCredentials) {
				clearCredentials();
			}
			setIsConnected(false);
		},
		[clearCredentials],
	);

	const handleDisconnect = useCallback(() => {
		disconnect({ clearCredentials: true });
	}, [disconnect]);

	// Disconnect when tab closes or host changes
	useEffect(() => {
		if (!isOpen || !host) {
			disconnect({ clearCredentials: true });
		}
		return () => disconnect({ clearCredentials: true });
	}, [isOpen, host, disconnect]);

	// Reset transient state when the host changes so stale errors and creds
	// from a previous host do not bleed into the new one.
	useEffect(() => {
		setError(null);
		setCredentials({ username: "", password: "" });
		setRequirementsOpen(false);
		setKeyboardLayout(loadRdpKeyboardLayout(host?.id, browserLanguages()));
	}, [host?.id]);

	const connect = useCallback(async () => {
		if (!host?.id || !isOpen) return;

		disconnect();
		setError(null);
		setIsConnecting(true);

		const { width: containerWidth, height: containerHeight } =
			measureDisplaySize(displayRef.current);

		let ticketData;
		try {
			const res = await rdpAPI.createTicket({
				hostId: host.id,
				username: credentials.username || undefined,
				password: credentials.password || undefined,
				keyboardLayout,
				width: containerWidth,
				height: containerHeight,
			});
			ticketData = res.data;
		} catch (err) {
			setIsConnecting(false);
			const serverMsg =
				err.response?.data?.error ||
				err.response?.data?.message ||
				err.message ||
				"";
			clearCredentials();
			setError({
				code: deriveCodeFromHttpError(err),
				message: serverMsg,
			});
			return;
		}

		const {
			ticket,
			websocketTunnelUrl,
			width = containerWidth,
			height = containerHeight,
		} = ticketData;
		if (!ticket || !websocketTunnelUrl) {
			setError({ code: "server_error", message: "Invalid ticket response" });
			setIsConnecting(false);
			return;
		}

		const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
		const baseUrl = `${protocol}//${window.location.host}${websocketTunnelUrl}`;
		const connectData = `ticket=${encodeURIComponent(ticket)}&width=${width}&height=${height}`;
		sentSizeRef.current = { width, height };

		try {
			const tunnel = new Guacamole.WebSocketTunnel(baseUrl);
			tunnelRef.current = tunnel;

			tunnel.onerror = (status) => {
				// disconnect() teardown can fire onerror with no status; ignore
				// that. Don't clobber an error already set by an earlier path.
				if (!status) return;
				setError((prev) =>
					prev
						? prev
						: guacErrorFromStatus(
								status,
								`Tunnel error (code ${status?.code ?? "?"})`,
							),
				);
				setIsConnecting(false);
				setIsConnected(false);
				clearCredentials();
			};

			tunnel.onstatechange = (state) => {
				if (state === Guacamole.Tunnel.State.CLOSED) {
					setIsConnected(false);
					setIsConnecting(false);
				}
			};

			const client = new Guacamole.Client(tunnel);
			clientRef.current = client;

			let clientConnected = false;
			const syncRemoteSize = () => {
				if (!clientConnected) return;
				const size = {
					width: evenFloor(displayRef.current?.offsetWidth ?? 0),
					height: evenFloor(displayRef.current?.offsetHeight ?? 0),
				};
				const last = sentSizeRef.current;
				if (
					size.width < MIN_REMOTE_DIMENSION ||
					size.height < MIN_REMOTE_DIMENSION ||
					(last && last.width === size.width && last.height === size.height)
				) {
					return;
				}
				sentSizeRef.current = size;
				client.sendSize(size.width, size.height);
			};

			client.onstatechange = (state) => {
				clientConnected = state === Guacamole.Client.State.CONNECTED;
				if (state === Guacamole.Client.State.CONNECTED) {
					setIsConnecting(false);
					setIsConnected(true);
					setError(null);
					clearCredentials();

					// Auto-focus the display element for keyboard input
					if (displayRef.current) {
						displayRef.current.focus();
					}

					// Scale display to fit after connection
					scaleDisplay();
					syncRemoteSize();
				} else if (
					state === Guacamole.Client.State.DISCONNECTED ||
					state === Guacamole.Client.State.CONNECTING
				) {
					// CONNECTING is initial; DISCONNECTED is final
					if (state === Guacamole.Client.State.DISCONNECTED) {
						setIsConnected(false);
						setIsConnecting(false);
					}
				}
			};

			client.onerror = (status) => {
				if (!status) return;
				setError((prev) =>
					prev
						? prev
						: guacErrorFromStatus(
								status,
								`RDP error (code ${status?.code ?? "?"})`,
							),
				);
				setIsConnecting(false);
				setIsConnected(false);
				clearCredentials();
			};

			// Clipboard sync: receive remote clipboard data
			client.onclipboard = (stream, mimetype) => {
				if (mimetype !== "text/plain") return;
				const reader = new Guacamole.StringReader(stream);
				let clipboardData = "";
				reader.ontext = (text) => {
					clipboardData += text;
				};
				reader.onend = () => {
					if (!clipboardData) return;
					if (!navigator.clipboard?.writeText) {
						setRemoteClipboard(clipboardData);
						return;
					}
					navigator.clipboard
						.writeText(clipboardData)
						.then(() => setRemoteClipboard(null))
						.catch(() => setRemoteClipboard(clipboardData));
				};
			};

			if (displayRef.current) {
				// Properly clean up existing child nodes
				while (displayRef.current.firstChild) {
					displayRef.current.removeChild(displayRef.current.firstChild);
				}
				displayRef.current.appendChild(client.getDisplay().getElement());

				const display = client.getDisplay();
				const element = display.getElement();
				display.onresize = () => scaleDisplay();

				const mouse = new Guacamole.Mouse(element);
				mouse.onmousedown =
					mouse.onmousemove =
					mouse.onmouseup =
						(mouseState) => {
							display.moveCursor(
								mouseState.x,
								mouseState.y,
								mouseState.left,
								mouseState.middle,
								mouseState.right,
							);
							client.sendMouseState(mouseState);
						};
				mouseRef.current = mouse;

				// Ctrl+V (and Cmd+V on macOS) is let through to the browser so its
				// paste event can sync the local clipboard before V reaches the remote.
				const isMac = /^mac/i.test(navigator.platform || "");
				const pasteModifiers = isMac
					? [...CTRL_KEYSYMS, ...COMMAND_KEYSYMS]
					: CTRL_KEYSYMS;
				const heldKeys = new Set();
				const commandUpRemotely = new Set();
				let pendingPasteKey = null;
				let pasteChord = { ctrl: false, command: false };
				let pasteReleaseOwed = false;
				let translatedPasteKey = null;
				let pasteFallbackTimer = null;

				const endTranslatedPaste = () => {
					client.sendKeyEvent(0, KEYSYM_CTRL_L);
				};
				const sendPendingPasteKey = () => {
					window.clearTimeout(pasteFallbackTimer);
					if (pendingPasteKey === null) return;
					const key = pendingPasteKey;
					pendingPasteKey = null;
					// Windows reads Win+V as clipboard history, so Cmd+V is sent as
					// Ctrl+V. Ctrl is also re-pressed if it was released before V went out.
					const translate = pasteChord.command && !pasteChord.ctrl;
					const wrapInCtrl =
						translate ||
						(pasteChord.ctrl && !CTRL_KEYSYMS.some((k) => heldKeys.has(k)));
					if (wrapInCtrl) client.sendKeyEvent(1, KEYSYM_CTRL_L);
					if (translate) {
						for (const k of COMMAND_KEYSYMS.filter((c) => heldKeys.has(c))) {
							client.sendKeyEvent(0, k);
							commandUpRemotely.add(k);
						}
					}
					client.sendKeyEvent(1, key);
					if (pasteReleaseOwed) {
						pasteReleaseOwed = false;
						client.sendKeyEvent(0, key);
						if (wrapInCtrl) endTranslatedPaste();
					} else if (wrapInCtrl) {
						translatedPasteKey = key;
					}
				};

				const keyboard = new Guacamole.Keyboard(displayRef.current);
				keyboard.onkeydown = (keysym) => {
					heldKeys.add(keysym);
					const isPaste =
						(keysym === KEYSYM_V || keysym === KEYSYM_V_UPPER) &&
						pasteModifiers.some((k) => heldKeys.has(k));
					if (isPaste && pendingPasteKey === null) {
						pendingPasteKey = keysym;
						pasteChord = {
							ctrl: CTRL_KEYSYMS.some((k) => heldKeys.has(k)),
							command: isMac && COMMAND_KEYSYMS.some((k) => heldKeys.has(k)),
						};
						pasteReleaseOwed = false;
						pasteFallbackTimer = window.setTimeout(
							sendPendingPasteKey,
							PASTE_FALLBACK_MS,
						);
						return true;
					}
					if (commandUpRemotely.size > 0 && !COMMAND_KEYSYMS.includes(keysym)) {
						for (const k of commandUpRemotely) client.sendKeyEvent(1, k);
						commandUpRemotely.clear();
					}
					client.sendKeyEvent(1, keysym);
					return false;
				};
				keyboard.onkeyup = (keysym) => {
					heldKeys.delete(keysym);
					// With Meta held, Guacamole releases V synchronously inside the
					// keydown, before the browser's paste event.
					if (keysym === pendingPasteKey) {
						pasteReleaseOwed = true;
						return;
					}
					if (commandUpRemotely.delete(keysym)) return;
					client.sendKeyEvent(0, keysym);
					if (keysym === translatedPasteKey) {
						translatedPasteKey = null;
						endTranslatedPaste();
					}
				};
				keyboardRef.current = keyboard;

				const handlePaste = (e) => {
					const text = e.clipboardData?.getData("text/plain");
					if (text) {
						const stream = client.createClipboardStream("text/plain");
						const writer = new Guacamole.StringWriter(stream);
						writer.sendText(text);
						writer.sendEnd();
					}
					sendPendingPasteKey();
				};
				const displayElement = displayRef.current;
				displayElement.addEventListener("paste", handlePaste);

				teardownInputRef.current = () => {
					window.clearTimeout(pasteFallbackTimer);
					keyboard.onkeydown = null;
					keyboard.onkeyup = null;
					keyboard.reset();
					displayElement.removeEventListener("paste", handlePaste);
				};

				const observer = new ResizeObserver(() => {
					scaleDisplay();
					window.clearTimeout(resizeTimerRef.current);
					resizeTimerRef.current = window.setTimeout(
						syncRemoteSize,
						RESIZE_DEBOUNCE_MS,
					);
				});
				observer.observe(displayRef.current);
				resizeObserverRef.current = observer;
			}

			client.connect(connectData);
		} catch (err) {
			setError({
				code: "rdp_unknown",
				message: err?.message || "Failed to connect",
			});
			setIsConnecting(false);
			disconnect({ clearCredentials: true });
		}
	}, [
		clearCredentials,
		host?.id,
		isOpen,
		credentials.username,
		credentials.password,
		keyboardLayout,
		disconnect,
		scaleDisplay,
	]);

	const handleCredentialKeyDown = useCallback(
		(e) => {
			if (e.key === "Enter") {
				connect();
			}
		},
		[connect],
	);

	const toggleFullscreen = () => {
		const container = displayRef.current?.closest(".rdp-viewer-container");
		if (!container) return;
		if (!document.fullscreenElement) {
			container.requestFullscreen?.();
		} else {
			document.exitFullscreen?.();
		}
	};

	useEffect(() => {
		const handler = () => {
			setIsFullscreen(!!document.fullscreenElement);
		};
		document.addEventListener("fullscreenchange", handler);
		return () => document.removeEventListener("fullscreenchange", handler);
	}, []);

	// Show the requirements checklist by default if the user has never connected
	// AND has no error yet — keeps the first-run experience guided without
	// shouting at users who already know the drill.
	const showIdleHelp = useMemo(
		() => !isConnected && !isConnecting && !error,
		[isConnected, isConnecting, error],
	);

	if (!host || !isOpen) return null;

	return (
		<div className="rdp-viewer-container flex flex-col h-[75vh] min-h-[540px] bg-secondary-800 rounded-lg overflow-hidden">
			<div className="flex items-center justify-between px-4 py-3 border-b border-secondary-600 shrink-0">
				<div className="flex items-center gap-2">
					<Monitor className="h-5 w-5 text-primary-500" />
					<span className="font-medium text-white">
						{host?.friendly_name || host?.hostname || host?.ip}
					</span>
					{isConnected ? (
						<span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-xs font-medium bg-green-900/50 text-green-400 border border-green-700/50">
							<span className="h-1.5 w-1.5 rounded-full bg-green-400" />
							Connected
						</span>
					) : (
						<span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-xs font-medium bg-secondary-700 text-secondary-400 border border-secondary-600">
							<span className="h-1.5 w-1.5 rounded-full bg-secondary-500" />
							Disconnected
						</span>
					)}
				</div>
				<div className="flex items-center gap-2">
					{!isConnected && !isConnecting && (
						<div className="flex flex-wrap gap-2 items-center justify-end">
							<div className="relative">
								<select
									aria-label="Keyboard layout"
									title="Keyboard layout of the Windows session"
									value={keyboardLayout}
									onChange={(e) => {
										setKeyboardLayout(e.target.value);
										if (host?.id)
											saveRdpKeyboardLayout(host.id, e.target.value);
									}}
									className="appearance-none pl-2 pr-7 py-1 min-h-[44px] md:min-h-0 text-sm rounded bg-secondary-700 text-white border border-secondary-600 focus:outline-none focus:ring-2 focus:ring-primary-500 w-44"
								>
									{RDP_KEYBOARD_LAYOUTS.map((l) => (
										<option key={l.value} value={l.value}>
											{l.label}
										</option>
									))}
								</select>
								<ChevronDown className="absolute right-2 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 pointer-events-none" />
							</div>
							<input
								type="text"
								placeholder="Username (optional)"
								autoComplete="off"
								value={credentials.username}
								onChange={(e) =>
									setCredentials((c) => ({
										...c,
										username: e.target.value,
									}))
								}
								onKeyDown={handleCredentialKeyDown}
								className="px-2 py-1 min-h-[44px] md:min-h-0 text-sm rounded bg-secondary-700 text-white border border-secondary-600 focus:outline-none focus:ring-2 focus:ring-primary-500 w-32"
							/>
							<input
								type="password"
								placeholder="Password (optional)"
								autoComplete="new-password"
								value={credentials.password}
								onChange={(e) =>
									setCredentials((c) => ({
										...c,
										password: e.target.value,
									}))
								}
								onKeyDown={handleCredentialKeyDown}
								className="px-2 py-1 min-h-[44px] md:min-h-0 text-sm rounded bg-secondary-700 text-white border border-secondary-600 focus:outline-none focus:ring-2 focus:ring-primary-500 w-32"
							/>
						</div>
					)}
					{!isConnected && (
						<button
							type="button"
							onClick={connect}
							disabled={isConnecting}
							className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md bg-primary-600 hover:bg-primary-500 text-white text-sm font-medium disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{isConnecting ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<RefreshCw className="h-4 w-4" />
							)}
							{isConnecting ? "Connecting..." : "Connect"}
						</button>
					)}
					{isConnected && (
						<>
							<button
								type="button"
								onClick={handleDisconnect}
								className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md bg-red-700 hover:bg-red-600 text-white text-sm font-medium"
							>
								<Power className="h-4 w-4" />
								Disconnect
							</button>
							<button
								type="button"
								onClick={toggleFullscreen}
								className="p-1.5 rounded hover:bg-secondary-600 text-secondary-300 hover:text-white"
								title={isFullscreen ? "Exit fullscreen" : "Fullscreen"}
							>
								{isFullscreen ? (
									<Minimize2 className="h-4 w-4" />
								) : (
									<Maximize2 className="h-4 w-4" />
								)}
							</button>
						</>
					)}
				</div>
			</div>

			{isConnected && remoteClipboard !== null && (
				<div className="flex items-start gap-2 px-4 py-2 border-b border-secondary-600 bg-secondary-900/60 shrink-0">
					<div className="flex-1 min-w-0">
						<label
							htmlFor="rdp-remote-clipboard"
							className="block text-xs text-secondary-300 mb-1"
						>
							Remote clipboard (select and copy; automatic copy needs HTTPS)
						</label>
						<textarea
							id="rdp-remote-clipboard"
							readOnly
							rows={2}
							value={remoteClipboard}
							onFocus={(e) => e.target.select()}
							className="w-full px-2 py-1 text-xs font-mono rounded bg-secondary-800 text-white border border-secondary-600 resize-y"
						/>
					</div>
					<button
						type="button"
						onClick={() => setRemoteClipboard(null)}
						aria-label="Dismiss remote clipboard"
						className="p-1.5 rounded hover:bg-secondary-600 text-secondary-300 hover:text-white min-h-[44px] md:min-h-0"
					>
						<X className="h-4 w-4" />
					</button>
				</div>
			)}

			<div className="flex-1 min-h-0 flex flex-col relative">
				{error && (
					<div className="absolute inset-0 flex items-start justify-center bg-secondary-900/95 z-10 p-4 overflow-y-auto">
						<div className="w-full flex justify-center pt-4">
							<ErrorPanel
								code={error.code}
								message={error.message}
								onRetry={connect}
							/>
						</div>
					</div>
				)}

				{isConnecting && !error && (
					<div className="absolute inset-0 flex items-center justify-center bg-secondary-900/80 z-10">
						<div className="flex flex-col items-center gap-2">
							<RefreshCw className="h-8 w-8 text-primary-500 animate-spin" />
							<span className="text-sm text-secondary-400">
								Connecting to RDP...
							</span>
						</div>
					</div>
				)}

				{showIdleHelp && (
					<div className="absolute inset-0 flex items-start justify-center bg-secondary-900/70 z-0 p-4 overflow-y-auto pointer-events-none">
						<div className="w-full flex justify-center pt-8 pointer-events-auto">
							<RequirementsChecklist
								open={requirementsOpen}
								onToggle={() => setRequirementsOpen((o) => !o)}
							/>
						</div>
					</div>
				)}

				<div
					ref={displayRef}
					data-shortcuts="off"
					// biome-ignore lint/a11y/noNoninteractiveTabindex: RDP display container needs focus for keyboard input capture
					tabIndex={0}
					className="flex-1 min-h-0 bg-black overflow-hidden outline-none"
					style={{ cursor: isConnected ? "default" : "not-allowed" }}
				/>
			</div>
		</div>
	);
};

export default RdpViewer;
