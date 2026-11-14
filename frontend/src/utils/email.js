export const EMAIL_INVALID_MESSAGE =
	"Enter a valid email address, such as name@example.com";

export const isValidEmail = (value) => /^[^\s@]+@[^\s@]+$/.test(value ?? "");

export const emailError = (value, original) => {
	const v = (value ?? "").trim();
	if (
		original !== undefined &&
		v.toLowerCase() === (original ?? "").trim().toLowerCase()
	)
		return "";
	return isValidEmail(v) ? "" : EMAIL_INVALID_MESSAGE;
};
