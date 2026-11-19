The person answered in the room of task ${{ task.identifier }}:

${{ steps.answer.outputs.text }}

Continue. If the spec changes, save it again with
`cotask task update ${{ task.identifier }} --description-file <file>`.
Deliver your reply: `question` when you need an answer, `spec` when the spec
in the task description is current.
