import type { Metadata } from "next";
import type { ReactNode } from "react";
import { AuthProvider } from "@/lib/auth-context";
import "@/styles/chat.css";

export const metadata: Metadata = {
  description: "vabobd chat — a 1:1 messenger web app",
  manifest: "/manifest.webmanifest",
  title: "vabobd chat",
};

export const viewport = {
  themeColor: "#111827",
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <head>
        <link rel="manifest" href="/manifest.webmanifest" />
        <link href="https://api.fontshare.com/v2/css?f[]=sentient@300,400&display=swap" rel="stylesheet" />
        <link
          href="https://fonts.googleapis.com/css2?family=Hanken+Grotesk:wght@400&display=swap"
          rel="stylesheet"
        />
      </head>
      <body>
        <AuthProvider>
          {children}
          <script
            dangerouslySetInnerHTML={{
              __html: `if ('serviceWorker' in navigator) { window.addEventListener('load', function () { navigator.serviceWorker.register('/sw.js').catch(function (err) { console.warn('Service worker registration failed:', err); }); }); }`,
            }}
          />
        </AuthProvider>
      </body>
    </html>
  );
}
