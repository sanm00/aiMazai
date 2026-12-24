on run argv
    set sessionName to item 1 of argv
    set projectName to item 2 of argv
    if sessionName starts with "临时对话 " then
        set scopeText to sessionName & return & "允许本次任务与本人多轮沟通。结束或取消对话后失效。"
    else
        set scopeText to "会话：" & sessionName & return & "允许此会话与本人多轮沟通，仅接收本人引用回复。"
    end if
    set validity to "渠道：" & (item 3 of argv) & return & "授权有效期：" & (item 4 of argv) & return & "预计到期：" & (item 5 of argv) & "（从授权成功起算）"
    set details to "当前目录：" & projectName & return & validity & return & return & scopeText & return & return & "现在不会发送消息。任务完成时不会再次弹窗。"
    try
        set choice to display dialog details with title "AI 马仔 · 允许远程交互？" buttons {"拒绝", "允许"} default button "拒绝" cancel button "拒绝" giving up after 60
        if gave up of choice then return "expired"
        if button returned of choice is "允许" then return "approved"
    on error number -128
        return "denied"
    end try
    return "denied"
end run
