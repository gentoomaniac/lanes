/** The inline error line of a form or section; renders nothing while there is no error. */
export function FormError({ message, role }: { message: string; role?: "alert" }) {
  if (!message) return null;
  return (
    <p className="form-error" role={role}>
      {message}
    </p>
  );
}
