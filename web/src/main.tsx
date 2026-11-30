import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

async function main() {
 const root=document.getElementById("root");
 if(!root)throw new Error("Application root element was not found");
 const operations=window.location.pathname.startsWith("/operations");
 // Load each dashboard and its global styles separately to avoid CSS collisions.
 const App=operations
  ? (await import("./app/App")).App
  : (await import("./App")).default;
 if(operations){await import("./styles/tokens.css");await import("./styles/globals.css");}
 createRoot(root).render(<StrictMode><App/></StrictMode>);
}
void main();
