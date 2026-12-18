import { mountApp } from "./App";
import "./styles/global.css";

const dispose = mountApp(document.getElementById("root")!);
if (import.meta.hot) import.meta.hot.dispose(dispose);
