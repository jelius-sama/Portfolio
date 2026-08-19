package types

type CtxOverride uint

const (
    COTemplNoHeader CtxOverride = iota
    CORenderFullPage
    CORenderBodyOnly
    CORenderHeadOnly
    CORenderHeadAndBody
)

