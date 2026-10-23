import { createApp } from "vue";
import App from "./App.vue";
import "./style.css";

const saved = localStorage.getItem("lps.theme");
document.documentElement.dataset.theme = saved === "dark" ? "dark" : "light";

createApp(App).mount("#app");
