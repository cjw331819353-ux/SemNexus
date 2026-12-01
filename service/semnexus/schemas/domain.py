from pydantic import BaseModel, ConfigDict, Field

CODE_PATTERN = r"^[a-z][a-z0-9_]{0,63}$"


class DomainCreate(BaseModel):
    code: str = Field(pattern=CODE_PATTERN, examples=["ecommerce"])
    name: str = Field(min_length=1, max_length=128, examples=["电商"])
    description: str | None = None
    owner: str | None = None


class DomainUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    description: str | None = None
    owner: str | None = None
    status: str | None = Field(None, pattern="^(active|inactive)$")


class SubjectCreate(BaseModel):
    code: str = Field(pattern=CODE_PATTERN, examples=["trade"])
    name: str = Field(min_length=1, max_length=128, examples=["交易"])
    parent_code: str | None = Field(None, description="父主題域 code；為空表示掛在業務域根下")
    description: str | None = None
    sort_order: int = 0


class SubjectUpdate(BaseModel):
    name: str | None = Field(None, min_length=1, max_length=128)
    description: str | None = None
    sort_order: int | None = None
    status: str | None = Field(None, pattern="^(active|inactive)$")
    parent_code: str | None = Field(None, description="移動到新的父主題域；傳空字符串表示移到根")


class SubjectOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)
    id: int
    code: str
    name: str
    path: str
    parent_id: int | None
    description: str | None
    sort_order: int
    status: str


class SubjectNode(SubjectOut):
    children: list["SubjectNode"] = []


class DomainOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)
    id: int
    code: str
    name: str
    description: str | None
    owner: str | None
    status: str
    subjects: list[SubjectNode] | None = None
