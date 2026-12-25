on run argv
    set details to "会话 " & (item 1 of argv) & return & "目录 " & (item 2 of argv) & return & "渠道 " & (item 3 of argv) & return & "有效期 " & (item 4 of argv) & "，预计到期 " & (item 5 of argv) & return & return & "将向本人发送指定原文或当前任务的最终回答，后续远程轮次的最终回答会自动发送。引用回复将提交给原会话，可能发送至云端模型并按现有权限操作本机。断开后已提交任务仍可能执行。仅在确认原会话及其权限后允许。"
    try
        set choice to display dialog details with title "AI 马仔 · 允许远程连接？" buttons {"拒绝", "允许"} default button "拒绝" cancel button "拒绝" giving up after 60
        if gave up of choice then return "expired"
        if button returned of choice is "允许" then return "approved"
    on error number -128
        return "denied"
    end try
    return "denied"
end run
