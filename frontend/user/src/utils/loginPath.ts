/** 供应商控制台有自己的登录入口，登录失效后不应回到买家登录页。 */
export const loginPathFor = (path: string) => (/^\/supplier(\/|$)/.test(path) ? '/supplier/login' : '/auth/login')
