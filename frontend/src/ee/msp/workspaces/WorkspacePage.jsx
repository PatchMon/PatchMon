import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, ExternalLink } from "lucide-react";
import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import PageHeader from "../../../components/layout/PageHeader";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { formatDate } from "../../../utils/api";
import { FLEET_PATH } from "../clientsModule";
import FleetNotice from "../fleet/FleetNotice";
import FormError from "../manage/FormError";
import { mspErrorText } from "../manage/useMspSave";
import { LoadingBlock } from "../vulnParts";
import CreationSteps from "./CreationSteps";
import DeleteWorkspaceModal from "./DeleteWorkspaceModal";
import FirstPassword from "./FirstPassword";
import StateBadge from "./StateBadge";
import { useWorkspaceAction } from "./useWorkspaceAction";
import { useWorkspaces } from "./useWorkspaces";
import { workspaceQuery, workspacesAPI } from "./workspacesApi";
import {
	canResume,
	conditionOf,
	isGone,
	noticeOf,
	sizeText,
} from "./workspaceText";

const DELETABLE = ["stopped", "suspended", "deleting"];

const signedInText = (signedIn) => {
	if (signedIn === null) return null;
	return signedIn ? "has signed in" : "has not signed in yet";
};

const Facts = ({ workspace }) => {
	const { administrator, connections } = workspace;
	const rows = [
		["Address", workspace.address],
		[
			"First administrator",
			[
				`${administrator.username} (${administrator.email})`,
				signedInText(administrator.signed_in),
			]
				.filter(Boolean)
				.join(", "),
		],
		["Hosts", workspace.hosts ?? workspace.counts?.total],
		["Database size", sizeText(workspace.size_bytes)],
		[
			"Database connections",
			connections && `${connections.used} open, at most ${connections.limit}`,
		],
		["Created", workspace.created_at && formatDate(workspace.created_at)],
		["Opened", workspace.active_at && formatDate(workspace.active_at)],
		["Suspended", workspace.suspended_at && formatDate(workspace.suspended_at)],
		["Deleted", workspace.deleted_at && formatDate(workspace.deleted_at)],
	].filter(([, value]) => value != null && value !== "");
	return (
		<section className="card p-4 sm:p-6">
			<dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
				{rows.map(([label, value]) => (
					<div key={label} className="min-w-0">
						<dt className="text-xs text-secondary-500 dark:text-secondary-400">
							{label}
						</dt>
						<dd className="mt-1 text-sm font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
							{value}
						</dd>
					</div>
				))}
			</dl>
		</section>
	);
};

const Actions = ({ workspace, server, onPassword }) => {
	const confirm = useConfirm();
	const [deleting, setDeleting] = useState(false);
	const { id, name, address } = workspace;
	const condition = conditionOf(workspace);
	const action = useWorkspaceAction({
		run: ({ call }) => call(id),
		onDone: (answer) =>
			answer.password && onPassword({ id, password: answer.password }),
	});
	const run = async (call, question) => {
		if (question && !(await confirm(question))) return;
		action.mutate({ call });
	};
	const locked = server?.state === "unlicensed";

	const buttons = [
		condition === "stopped" && {
			label: "Continue creation",
			main: true,
			disabled: locked,
			click: () => run(workspacesAPI.continueCreation),
		},
		condition === "still_open" && {
			label: "Suspend again",
			main: true,
			click: () => run(workspacesAPI.suspend),
		},
		canResume(workspace) && {
			label: "Resume",
			main: true,
			disabled: locked,
			click: () => run(workspacesAPI.resume),
		},
		condition === "active" &&
			workspace.administrator.signed_in === false && {
				label: "New first password",
				click: () =>
					run(workspacesAPI.firstPassword, {
						title: `New first password for ${workspace.administrator.username}?`,
						message: "The first password from before stops working.",
						confirmLabel: "Make new password",
					}),
			},
		["active", "unreachable"].includes(condition) && {
			label: "Suspend",
			click: () =>
				run(workspacesAPI.suspend, {
					title: `Suspend ${name}?`,
					message:
						"Its address stops answering, its agents and open terminals are cut off and its jobs stop. Nothing is deleted, and you can resume it. Patch runs and reboots that are due meanwhile are not made up for afterwards.",
					confirmLabel: "Suspend",
				}),
		},
		condition === "deleted" && {
			label: "Release the address",
			click: () =>
				run(workspacesAPI.release, {
					title: `Release ${address}?`,
					message: `Whoever opens ${address} after that reaches this server's own sign-in page. Do this once none of the old agents is running any more.`,
					confirmLabel: "Release address",
				}),
		},
		DELETABLE.includes(condition) && {
			label: "Delete",
			danger: true,
			click: () => setDeleting(true),
		},
	].filter(Boolean);
	if (buttons.length === 0) return null;

	return (
		<div className="flex flex-col gap-3">
			<div className="flex flex-wrap gap-3">
				{buttons.map(({ label, main, danger, disabled, click }) => (
					<button
						key={label}
						type="button"
						onClick={click}
						disabled={disabled || action.isPending}
						className={`${main ? "btn-primary" : danger ? "btn-danger" : "btn-outline"} min-h-[44px] disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0`}
					>
						{label}
					</button>
				))}
			</div>
			{locked && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					{server.message}
				</p>
			)}
			<FormError>
				{action.error &&
					mspErrorText(action.error, "Could not change the workspace")}
			</FormError>
			{deleting && (
				<DeleteWorkspaceModal
					workspace={workspace}
					onClose={() => setDeleting(false)}
				/>
			)}
		</div>
	);
};

const WorkspacePage = ({ first, onPassword }) => {
	const { id } = useParams();
	const { canManage, server } = useWorkspaces({ onPage: true });
	const {
		data: workspace,
		isPending,
		error,
		refetch,
	} = useQuery(workspaceQuery(id));

	const back = (
		<Link
			to={FLEET_PATH}
			className="inline-flex min-h-[44px] items-center gap-2 self-start text-sm text-secondary-600 hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white md:min-h-0"
		>
			<ArrowLeft className="h-4 w-4" aria-hidden="true" />
			Back to Fleet
		</Link>
	);

	if (isPending) return <LoadingBlock />;
	if (!workspace) {
		return (
			<div className="flex flex-col gap-4">
				<PageHeader title="Workspace" />
				{back}
				{error?.response?.status === 404 ? (
					<div className="card p-8 text-center text-secondary-600 dark:text-secondary-300">
						This workspace could not be found.
					</div>
				) : (
					<ErrorPanel
						title="Could not load this workspace"
						error={error}
						onRetry={refetch}
					/>
				)}
			</div>
		);
	}

	const condition = conditionOf(workspace);
	const notice = noticeOf(workspace);
	const reason = workspace.creation?.error ?? workspace.last_error;
	const password = first?.id === workspace.id ? first.password : null;

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			<PageHeader title={workspace.name} />
			{back}
			<div className="flex flex-wrap items-center gap-3">
				<h1 className="min-w-0 text-lg font-semibold text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
					{workspace.name}
				</h1>
				<StateBadge workspace={workspace} />
				{condition === "active" && (
					<a
						href={`https://${workspace.address}`}
						target="_blank"
						rel="noopener noreferrer"
						className="inline-flex min-h-[44px] items-center gap-1 text-sm text-primary-600 hover:underline dark:text-primary-400 md:min-h-0"
					>
						Open workspace
						<ExternalLink className="h-4 w-4" aria-hidden="true" />
						<span className="sr-only">in a new tab</span>
					</a>
				)}
			</div>

			{(notice || reason) && (
				<FleetNotice tone={condition === "upgrading" ? "info" : undefined}>
					{notice && <p>{notice}</p>}
					{reason && <p className={notice ? "mt-1" : ""}>{reason}</p>}
				</FleetNotice>
			)}

			{workspace.creation && (
				<section className="card flex flex-col gap-4 p-4 sm:p-6">
					<CreationSteps creation={workspace.creation} />
					{workspace.creation.running && (
						<p
							role="status"
							className="text-sm text-secondary-600 dark:text-secondary-300"
						>
							{password
								? "Stay on this page: the first password shows here when the workspace is ready."
								: "This can take a minute."}
						</p>
					)}
				</section>
			)}

			{condition === "active" && password && (
				<FirstPassword
					key={password}
					workspace={workspace}
					password={password}
				/>
			)}

			{canManage ? (
				<Actions
					key={workspace.id}
					workspace={workspace}
					server={server}
					onPassword={onPassword}
				/>
			) : (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					Only a superadmin can change workspaces.
				</p>
			)}
			<Facts workspace={workspace} />
			{canManage && !isGone(workspace) && (
				<p className="text-xs text-secondary-600 dark:text-secondary-300">
					Your backup has to cover this workspace's database, PatchMon's own and
					the .env file. Without them the workspace cannot be restored.
				</p>
			)}
		</div>
	);
};

export default WorkspacePage;
