export async function request(path, options = {}) {
  const response = await fetch(path, options);
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(payload.error || `Request failed (${response.status})`);
  return payload;
}

export function pay(requestBody, idempotencyKey, pin, deviceID) {
  return request("/payments", { method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey, "X-USSD-PIN": pin, "X-USSD-Device": deviceID }, body: JSON.stringify(requestBody) });
}
export const getBalance = (accountID) => request(`/api/ussd/accounts/${encodeURIComponent(accountID)}/balance`);
export const getHistory = (accountID) => request(`/api/ussd/accounts/${encodeURIComponent(accountID)}/transactions`);
export const getMerchant = (code) => request(`/api/ussd/merchants/${encodeURIComponent(code)}`);
export const reportProblem = (body) => request("/api/ussd/problems", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
