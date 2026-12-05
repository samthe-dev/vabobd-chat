export default function Home() {
  return (
    <main
      style={{
        alignItems: "center",
        display: "flex",
        flexDirection: "column",
        justifyContent: "center",
        minHeight: "100vh",
        padding: "2rem",
        textAlign: "center",
      }}
    >
      <h1 style={{ fontSize: "2rem", margin: "0 0 1rem" }}>vabobd chat</h1>
      <p style={{ margin: "0 0 0.5rem", maxWidth: "32rem" }}>
        This is a placeholder shell. The chat UI is the next step and has not
        been built yet.
      </p>
      <p style={{ margin: 0, maxWidth: "32rem" }}>
        The backend API lives at{" "}
        <a href="https://chat-connection.vabobd.top">
          chat-connection.vabobd.top
        </a>
        .
      </p>
    </main>
  );
}
