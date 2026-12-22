import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import BackupPasswordReminder from "../../components/dashboard/BackupPasswordReminder";
import { AuthContext } from "../../contexts/AuthContext";
import { ToastProvider } from "../../contexts/ToastContext";

const api = vi.hoisted(() => ({ update: vi.fn() }));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	userPreferencesAPI: { update: api.update },
}));

const TITLE = "Set a backup password, so you can always sign in.";

const Harness = ({ initial }) => {
	const [user, setUser] = useState(initial);
	return (
		<AuthContext.Provider
			value={{
				user,
				setBackupPasswordReminder: (shown) =>
					setUser((u) => ({ ...u, show_backup_password_reminder: shown })),
			}}
		>
			<BackupPasswordReminder />
		</AuthContext.Provider>
	);
};

const renderFor = (user) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<ToastProvider>
				<MemoryRouter>
					<Harness initial={user} />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const dismissButton = () =>
	screen.getByRole("button", { name: "Dismiss the backup password reminder" });

describe("BackupPasswordReminder", () => {
	beforeEach(() => {
		api.update.mockReset().mockResolvedValue({ data: {} });
	});

	it("links to the Set a Password section", () => {
		renderFor({ id: "u1", show_backup_password_reminder: true });
		expect(screen.getByRole("region", { name: TITLE })).toBeInTheDocument();
		expect(
			screen.getByRole("link", { name: "Set a password" }),
		).toHaveAttribute("href", "/settings/profile?tab=password#set-password");
	});

	it.each([
		["says no", { id: "u1", show_backup_password_reminder: false }],
		["says nothing", { id: "u1", can_set_first_password: true }],
	])("shows nothing when the server %s", (_label, user) => {
		renderFor(user);
		expect(screen.queryByText(TITLE)).toBeNull();
	});

	it("saves the dismissal to the account and keeps keyboard focus", async () => {
		renderFor({ id: "u1", show_backup_password_reminder: true });
		fireEvent.click(dismissButton());
		await waitFor(() => expect(screen.queryByText(TITLE)).toBeNull());
		expect(api.update).toHaveBeenCalledWith({
			backup_password_reminder_dismissed: true,
		});
		expect(screen.getByText(/^Reminder dismissed\./)).toHaveFocus();
	});

	it("comes back with a message when the dismissal is not saved", async () => {
		api.update.mockRejectedValue(new Error("offline"));
		renderFor({ id: "u1", show_backup_password_reminder: true });
		fireEvent.click(dismissButton());
		expect(
			await screen.findByText(
				"Could not dismiss the reminder. Please try again.",
			),
		).toBeInTheDocument();
		expect(screen.getByText(TITLE)).toBeInTheDocument();
		expect(dismissButton()).toHaveFocus();
	});

	it("leaves focus where the user has moved it when the dismissal fails", async () => {
		let fail;
		api.update.mockReturnValue(
			new Promise((_resolve, reject) => {
				fail = reject;
			}),
		);
		renderFor({ id: "u1", show_backup_password_reminder: true });
		const elsewhere = document.createElement("button");
		document.body.append(elsewhere);
		fireEvent.click(dismissButton());
		await waitFor(() =>
			expect(screen.getByText(/^Reminder dismissed\./)).toHaveFocus(),
		);
		elsewhere.focus();
		fail(new Error("offline"));
		expect(await screen.findByText(TITLE)).toBeInTheDocument();
		expect(elsewhere).toHaveFocus();
		elsewhere.remove();
	});
});
