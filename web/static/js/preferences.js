// Runs before the stylesheet so saved display preferences apply without a flash.
(() => {
  const root = document.documentElement;
  root.classList.add("js");

  const read = (key) => {
    try {
      return localStorage.getItem(key);
    } catch {
      // Storage may be unavailable in a restricted browser session.
      return null;
    }
  };

  // Dark is the default; light is an explicit opt-in.
  const applyTheme = () => {
    root.dataset.theme = read("jobby.theme") === "light" ? "light" : "dark";
  };

  applyTheme();
  window.addEventListener("storage", (event) => {
    if (event.key === "jobby.theme" || event.key === null) applyTheme();
  });

  if (read("jobby.hideSalaries") === "true") {
    root.dataset.salaryPrivacy = "true";
  }
})();
