const tokenInput = () => document.querySelector("#admin-token").value.trim();
const otpInput = () => document.querySelector("#admin-otp").value.trim();

export async function request(path, options = {}) {
  const headers = new Headers(options.headers || {});
  headers.set("Authorization", `Bearer ${tokenInput()}`);
  headers.set("X-Admin-OTP", otpInput());
  if (options.body) headers.set("Content-Type", "application/json");
  const response = await fetch(`/api/admin${path}`, { ...options, headers });
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(payload.error || `Request failed (${response.status})`);
  return payload;
}

export const getSummary = () => request("/summary");
export const getTransactions = () => request("/transactions");
export const getMerchants = () => request("/merchants");
export const checkLedger = () => request("/ledger/check");
export const setMerchantStatus = (code, status) => request(`/merchants/${encodeURIComponent(code)}/status`, { method: "PATCH", body: JSON.stringify({ status }) });
