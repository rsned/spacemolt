// Label buttons: POST {id, pilot, label, note} to /label and mark the row.
document.addEventListener("click", async (ev) => {
  const btn = ev.target.closest("button[data-label]");
  if (!btn) return;
  const tr = btn.closest("tr");
  const note = tr.querySelector("input.note");
  const status = tr.querySelector(".status");
  const body = {
    id: tr.dataset.id,
    pilot: tr.dataset.pilot,
    label: btn.dataset.label,
    note: note ? note.value : "",
  };
  try {
    const resp = await fetch("/label", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    status.textContent = resp.ok ? body.label : "error: " + (await resp.text());
  } catch (e) {
    status.textContent = "error";
  }
});
