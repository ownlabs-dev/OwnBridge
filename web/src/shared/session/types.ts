// The signed-in person (GET /api/me). Admins additionally manage the people who may sign in.
export type Me = {
  id: string
  email: string
  admin: boolean
  // The language saved for them ("" before one was saved).
  language: string
}
