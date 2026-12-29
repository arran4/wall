const token = location.hash.slice(1);
if (/^[a-f0-9]{64}$/.test(token)) {
  document.getElementById("invite-token").value = token;
  history.replaceState(null, "", location.pathname);
}
