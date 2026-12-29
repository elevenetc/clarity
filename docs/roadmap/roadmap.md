# Clarity roadmap

## Proposed improvements

| Proposal                                                    | Goal                                                                                          | First step                                                                 |
|-------------------------------------------------------------|-----------------------------------------------------------------------------------------------|----------------------------------------------------------------------------|
| [Move routine orchestration into the app](orchestration.md) | Reduce the cost and duration of multi-card tasks and let users stop one worker independently. | Measure how much time and model usage goes into coordination and recovery. |
| [Move the orchestration core into a Go CLI](cli.md)         | Test and benchmark orchestration without the UI, run it headless in a container.              | Port the read-only core and compare its output with the JS core.            |
