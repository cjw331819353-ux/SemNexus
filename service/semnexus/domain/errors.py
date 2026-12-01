class AppError(Exception):
    status = 400
    title = "Bad Request"

    def __init__(self, detail: str):
        super().__init__(detail)
        self.detail = detail


class NotFound(AppError):
    status = 404
    title = "Not Found"


class Conflict(AppError):
    status = 409
    title = "Conflict"


class Invalid(AppError):
    status = 422
    title = "Unprocessable Entity"


class Forbidden(AppError):
    status = 403
    title = "Forbidden"


class Unavailable(AppError):
    status = 503
    title = "Service Unavailable"
