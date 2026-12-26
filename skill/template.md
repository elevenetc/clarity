# <Title>

Sources: <ticket ID / file / link>  · Clarified: <YYYY-MM-DD>

## Goal

<1–3 sentences: what must exist when done and how to verify it.>

## Actors

| Actor  | Kind                                   | Role                        |
|--------|----------------------------------------|-----------------------------|
| <name> | human / service / external / scheduler | <what it does in this task> |

## Entities

| Entity | Properties / constraints       | Notes                        |
|--------|--------------------------------|------------------------------|
| <name> | <field: type, limits, formats> | <relations, new vs existing> |

## Flows

### F1. <Simple scenario>

1. <Actor> → <action> → <result>
2. ...
    - alt: <condition> → <outcome> (inferred)

### F2. <Complex scenario>

```mermaid
sequenceDiagram
    participant A as <Actor>
    participant B as <Actor / grouped subsystem>
    A->>B: <action>
    alt <condition>
        B-->>A: <result>
    else <failure>
        B-->>A: <error>
    end
```

## Implementation steps

1. <concrete step> — <done when ...> · `easy`
2. <concrete step> — <done when ...> · `mid`
3. ...

<!-- Omit Unclear and both subsections for an existing implementation. -->

## Unclear

### Blocking

- **Q1.** <question>
    - a) <option> (default — <why>)
    - b) <option>

### Non-blocking

- **Q2.** <question> — assumed: <default> (inferred)

<!-- Add the Decisions section only after the first question is resolved. -->

## Decisions

- Q<n>: <answer>

<!-- Add the Changes section only after the first scope change (extend mode). -->

## Changes

- <YYYY-MM-DD>: <short summary of the change>
