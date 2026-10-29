import { createApp } from "vue";
import App from "./App.vue";
import "./style.css";
import "./theme/fluent/tokens.css";
import "./theme/fluent/components.css";

const saved = localStorage.getItem("lps.theme");
const dark = saved === "dark";
document.documentElement.dataset.theme = dark ? "dark" : "light";
document.documentElement.classList.toggle("dark", dark);

createApp(App).mount("#app");
