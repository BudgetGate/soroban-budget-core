#![no_std]
use soroban_sdk::{contract, contractimpl, symbol_short, Env, Address, BytesN};

#[contract]
pub struct StorageContract;

#[contractimpl]
impl StorageContract {
    pub fn run(env: Env, target: Address) {
        env.storage().instance().set(&symbol_short!("INST"), &1u32);
        env.storage().temporary().set(&symbol_short!("TEMP"), &2u32);
        env.storage().persistent().set(&symbol_short!("PERS"), &3u32);
        env.events().publish((symbol_short!("evt"),), 4u32);
        let _: u32 = env.invoke_contract(&target, &symbol_short!("ping"), soroban_sdk::vec![&env]);
    }
}
