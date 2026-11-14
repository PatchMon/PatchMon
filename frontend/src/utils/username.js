export const USERNAME_AT_MESSAGE =
	"Username cannot contain @. Use the email field for an email address.";

export const usernameAtError = (value, original) => {
	const v = (value ?? "").trim();
	if (original !== undefined && v === (original ?? "").trim()) return "";
	return v.includes("@") ? USERNAME_AT_MESSAGE : "";
};
