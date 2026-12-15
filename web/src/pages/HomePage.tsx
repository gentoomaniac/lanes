import { useSession } from "../session";

export function HomePage() {
  const { user } = useSession();
  return (
    <main className="page">
      <h1>Welcome, {user?.name}</h1>
    </main>
  );
}
